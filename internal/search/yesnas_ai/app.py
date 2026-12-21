"""HTTP API of the AI service (see "AI service API conventions" in the repo README).

The service is stateless: it only receives images and returns results, without touching the database or saving any file. Images arrive with the request (multipart),
and no local directory is read: the AI service is often on another machine (a Mac at home, a PC with a GPU) that shares no files with the backend.

  GET  /health   version and available hardware acceleration
  GET  /models   supported tasks and models; for each model in the catalog, whether it is downloaded and the download progress
  POST /models/{id}/download  download a model in the background (automatically picks the reachable, faster of huggingface.co and hf-mirror.com)
  DELETE /models/{id}  delete a downloaded model to free disk space (it can be downloaded again)
  GET  /config   whether to use GPU or CPU (device: auto / gpu / cpu), which GPUs this machine has; CPU thread count, core count, memory
  PUT  /config   {"device": "cpu"} changes what computes; loaded models are unloaded and reloaded with the new setting next time;
                 {"threads": 2} sets the threads per model when computing on the CPU (0 is auto); loaded models are unloaded;
                 {"parallel": 1} sets how many photos are computed at once (0 is auto)
  POST /predict  image: the image file; tasks: JSON,
                 for example {"face": {"model": "antelopev2", "min_score": 0.5}, "clip": {}, "ocr": {}}.
                 No image is sent when only text vectors are computed: {"clip.text": {"texts": ["sunset at the beach", "birthday cake"]}}

When the environment variable YESNAS_AI_TOKEN is set, every request except /health must carry Authorization: Bearer <token>.
"""

from __future__ import annotations

import ctypes
import gc
import json
import logging
import os
import threading
import time

import cv2
import numpy as np
from fastapi import (
    Body,
    Depends,
    FastAPI,
    File,
    Form,
    Header,
    HTTPException,
    UploadFile,
)

from . import __version__, runtime
from . import models as model_files
from .face import FaceModel

log = logging.getLogger(__name__)

TOKEN = os.environ.get("YESNAS_AI_TOKEN", "")
DEFAULT_FACE_MODEL = os.environ.get("YESNAS_AI_FACE_MODEL", "antelopev2")
DEFAULT_CLIP_MODEL = os.environ.get("YESNAS_AI_CLIP_MODEL", "chinese-clip-vit-h-14")
MAX_TEXTS = 256
MAX_IMAGE_BYTES = 30 << 20

app = FastAPI(title="YesNAS recognition", version=__version__)

_face_models: dict[str, FaceModel] = {}
_face_lock = threading.Lock()
_clip_models: dict = {}
_ocr_model = None
_ocr_lock = threading.Lock()
_clip_loading: set[str] = set()
_clip_lock = threading.Lock()
# The last time each model was used ("face:buffalo_l", "clip:chinese-clip-vit-b-16", "ocr"); models idle for long are unloaded, see unload_idle
_last_used: dict[str, float] = {}


def touch(key: str) -> None:
    _last_used[key] = time.monotonic()


class Slots:
    """How many photos are computed at once (face, semantic, text): at most runtime.parallel(), the rest queue. The limit can be changed in the settings and is re-read on each entry.
    On a Raspberry Pi it is 1: each model already uses all its configured threads, so computing together would only compete for CPU and double the memory.
    Computing only text vectors (the search box) does not queue here, so searches never wait for background processing"""

    def __init__(self):
        self.cond = threading.Condition()
        self.busy = 0

    def __enter__(self):
        with self.cond:
            while self.busy >= runtime.parallel():
                self.cond.wait()
            self.busy += 1

    def __exit__(self, *exc):
        with self.cond:
            self.busy -= 1
            self.cond.notify_all()

    def take_all(self) -> None:
        """Wait until nothing is being computed, then keep everything else waiting until give_back"""
        with self.cond:
            while self.busy:
                self.cond.wait()
            self.busy = 1 << 30

    def give_back(self) -> None:
        with self.cond:
            self.busy = 0
            self.cond.notify_all()


_slots = Slots()


def missing(name: str) -> HTTPException:
    return HTTPException(status_code=503, detail=f"Model {name} has not been downloaded yet; download it in Settings → Smart recognition")


def face_model(name: str) -> FaceModel:
    """Get a face model by name, loading it on first use (downloading first if needed). Loading is slow, so it happens only once when several requests arrive together"""
    if name not in model_files.INSIGHTFACE_PACKS:
        raise HTTPException(status_code=400, detail=f"Unknown face model: {name}")
    if not model_files.AUTO_DOWNLOAD and not model_files.downloaded(name):
        raise missing(name)
    touch(f"face:{name}")
    with _face_lock:
        if name not in _face_models:
            _face_models[name] = FaceModel(name)
        return _face_models[name]


def clip_model(name: str):
    """Load a CLIP model (downloading several GB first if needed), returning at once if already loaded. PyTorch is imported only when needed, so startup is fast when only faces are used"""
    with _clip_lock:
        if name in _clip_models:
            return _clip_models[name]
        _clip_loading.add(name)
    try:
        model = load_clip(name)
        with _clip_lock:
            _clip_models[name] = model
        return model
    finally:
        with _clip_lock:
            _clip_loading.discard(name)


def load_clip(name: str):
    """Pick the semantic search implementation by environment; both compute the same vectors (verified in scripts/export_clip_onnx.py):
    use PyTorch when it is installed, a GPU is present and the original model is downloaded (fast on Apple silicon and NVIDIA GPUs); otherwise use the ONNX build,
    which needs no PyTorch (Docker image, Raspberry Pi, N100)"""
    torch_gpu = not runtime.cpu_only() and gpu_info()["torch"] is not None
    if model_files.has_torch() and model_files.has_hf(name) and (torch_gpu or not model_files.has_onnx(name)):
        from .clip import ClipModel

        return ClipModel(name)
    from .clip_onnx import ClipOnnx, ClipstralOnnx

    model_files.onnx_model(name)
    return ClipstralOnnx(name) if name in model_files.ONNX_ONLY else ClipOnnx(name)


def ocr_model():
    """Text recognition model, loaded on first use (the models ship with the rapidocr package; takes a few seconds)"""
    global _ocr_model
    touch("ocr")
    with _ocr_lock:
        if _ocr_model is None:
            from .ocr import OcrModel

            _ocr_model = OcrModel()
        return _ocr_model


def ready_clip(name: str):
    """The CLIP model used by the request: if not loaded yet, load it in the background and reply 503 this time; the backend comes back a moment later (not a failure)"""
    if name not in model_files.CLIP_MODELS:
        raise HTTPException(status_code=400, detail=f"Unknown CLIP model: {name}")
    touch(f"clip:{name}")
    with _clip_lock:
        model = _clip_models.get(name)
        loading = name in _clip_loading
    if model is not None:
        return model
    if not model_files.AUTO_DOWNLOAD and not model_files.downloaded(name):
        raise missing(name)
    if not loading:
        threading.Thread(target=clip_model, args=(name,), daemon=True).start()
    raise HTTPException(status_code=503, detail=f"CLIP model {name} is downloading or loading; try again later")


def unload_idle(now: float | None = None) -> list[str]:
    """Unload models idle for more than runtime.unload_after() seconds and return which ones were unloaded. Models of the old tier that nobody uses after a tier change are unloaded the same way.
    A request that is computing still holds the model, and it is only really freed when that finishes"""
    global _ocr_model
    after = runtime.unload_after()
    if after <= 0:
        return []
    now = time.monotonic() if now is None else now
    idle = [k for k, t in list(_last_used.items()) if now - t > after]
    gone = []
    for key in idle:
        kind, _, name = key.partition(":")
        if kind == "face":
            with _face_lock:
                if _face_models.pop(name, None) is not None:
                    gone.append(key)
        elif kind == "clip":
            with _clip_lock:
                if _clip_models.pop(name, None) is not None:
                    gone.append(key)
        elif kind == "ocr":
            with _ocr_lock:
                if _ocr_model is not None:
                    _ocr_model = None
                    gone.append(key)
        _last_used.pop(key, None)
    if gone:
        release_memory()
        log.info("idle for over %d s, unloaded models: %s", after, ", ".join(gone))
    return gone


def release_memory() -> None:
    """Run garbage collection, then have glibc return the freed memory to the system (otherwise the process memory does not go down)"""
    gc.collect()
    try:
        ctypes.CDLL("libc.so.6").malloc_trim(0)
    except (OSError, AttributeError):  # not on macOS
        pass


def _unload_loop() -> None:
    while True:
        time.sleep(30)
        try:
            unload_idle()
        except Exception:  # do not let the background thread exit on an unexpected error
            log.exception("unloading idle models failed")


threading.Thread(target=_unload_loop, daemon=True, name="unload-idle").start()


def check_token(authorization: str = Header(default="")) -> None:
    if TOKEN and authorization != f"Bearer {TOKEN}":
        raise HTTPException(status_code=401, detail="Invalid token")


@app.get("/health")
def health() -> dict:
    return {"status": "ok", "version": __version__, "providers": runtime.providers(), "device": runtime.describe()}


@app.get("/models", dependencies=[Depends(check_token)])
def models() -> dict:
    loaded = set(_face_models) | set(_clip_models)
    catalog = [
        {
            **m,
            "downloaded": model_files.downloaded(m["id"]),
            "loaded": m["id"] in loaded,
            "progress": model_files.progress(m["id"]),
        }
        for m in model_files.CATALOG
    ]
    return {
        "catalog": catalog,
        "storage": model_files.storage(),
        "auto_download": model_files.AUTO_DOWNLOAD,
        "face": {
            "default": DEFAULT_FACE_MODEL,
            "available": ["antelopev2", "buffalo_l"],
            "loaded": sorted(_face_models),
            "dim": 512,
        },
        "clip": {
            "default": DEFAULT_CLIP_MODEL,
            "available": model_files.CLIP_MODELS,
            "loaded": sorted(_clip_models),
        },
    }


@app.post("/models/{name}/download", dependencies=[Depends(check_token)])
def download_model(name: str) -> dict:
    # PyTorch installed and a GPU present: download the original (faster on PyTorch); otherwise the ONNX build
    original = model_files.has_torch() and not runtime.cpu_only() and gpu_info()["torch"] is not None
    try:
        model_files.start_download(name, original=original and name in model_files.CLIP_REPOS)
    except KeyError as e:
        raise HTTPException(status_code=404, detail=f"Unknown model: {name}") from e
    return {"downloaded": model_files.downloaded(name), "progress": model_files.progress(name)}


@app.delete("/models/{name}", dependencies=[Depends(check_token)])
def delete_model(name: str) -> dict:
    # Unload the loaded ones first (a request that is computing holds the old object and frees it when done)
    with _face_lock:
        _face_models.pop(name, None)
    with _clip_lock:
        _clip_models.pop(name, None)
    release_memory()
    try:
        model_files.delete(name)
    except KeyError as e:
        raise HTTPException(status_code=404, detail=f"Unknown model: {name}") from e
    except RuntimeError as e:
        raise HTTPException(status_code=409, detail=str(e)) from e
    return {"downloaded": model_files.downloaded(name)}


_gpu_cache: dict | None = None


def gpu_info() -> dict:
    """Which GPUs this machine has: onnx is the ONNX Runtime acceleration used for faces, torch is the PyTorch device used for semantic search (cuda / mps)"""
    global _gpu_cache
    if _gpu_cache is None:
        onnx = [p for p in runtime.all_providers() if p != "CPUExecutionProvider"]
        torch_dev = None
        if model_files.has_torch():  # do not import when PyTorch is not installed (ONNX build); importing is slow
            from .clip import gpu_device

            torch_dev = gpu_device()
        _gpu_cache = {"available": bool(onnx or torch_dev), "onnx": onnx, "torch": torch_dev}
    return _gpu_cache


def _gpu_usable() -> bool:
    info = gpu_info()
    return bool(info["onnx"] or info["torch"])


runtime.gpu_usable = _gpu_usable


@app.get("/config", dependencies=[Depends(check_token)])
def get_config() -> dict:
    return {
        "device": runtime.device_pref(),
        "gpu": gpu_info(),
        "speed": runtime.speeds(),
        "threads": runtime.threads_pref(),
        "parallel": runtime.parallel_pref(),
        "parallel_auto": runtime.auto_parallel(),
        "parallel_max": runtime.MAX_PARALLEL,
        "unload_after": runtime.unload_after(),
        "loaded": sorted([*(f"face:{n}" for n in _face_models), *(f"clip:{n}" for n in _clip_models)])
        + (["ocr"] if _ocr_model is not None else []),
        "threads_auto": runtime.auto_threads(),
        "cpus": runtime.cpu_count(),
        "memory": runtime.memory(),
    }


@app.put("/config", dependencies=[Depends(check_token)])
def put_config(
    device: str | None = Body(None, embed=True),
    threads: int | None = Body(None, embed=True),
    parallel: int | None = Body(None, embed=True),
) -> dict:
    global _ocr_model
    try:
        if device is None and threads is None and parallel is None:
            return get_config()
        # Do not unload models if the settings are unchanged: YesNAS sends the thread count before every recognition round, and unloading the models each time made image search reload for several seconds
        changed = (device is not None and device != runtime.device_pref()) or (threads is not None and threads != runtime.threads_pref())
        if device is not None:
            runtime.set_device_pref(device)
        if threads is not None:
            runtime.set_threads_pref(threads)
        if parallel is not None:
            runtime.set_parallel_pref(parallel)
    except ValueError as e:
        raise HTTPException(status_code=400, detail=str(e)) from e
    if not changed:
        return get_config()
    with _ocr_lock:
        _ocr_model = None
    # Unload the loaded models so they are reloaded with the new settings next time (a request in use holds the old object and frees it when done)
    with _face_lock:
        _face_models.clear()
    with _clip_lock:
        _clip_models.clear()
    release_memory()
    return get_config()


def _unload() -> None:
    global _ocr_model
    with _ocr_lock:
        _ocr_model = None
    with _face_lock:
        _face_models.clear()
    with _clip_lock:
        _clip_models.clear()


@app.post("/bench", dependencies=[Depends(check_token)])
def bench(tasks: str = Form(...)) -> dict:
    """Time the same work on the graphics card and on the CPU, so the two can be compared on the web UI.
    Holds every slot, so no other image is recognized meanwhile; the setting is put back after."""
    wanted = json.loads(tasks)
    if not _gpu_usable():
        return get_config()
    img = np.random.default_rng(1).integers(0, 255, (768, 1024, 3), dtype=np.uint8)
    pref = runtime.device_pref()
    _slots.take_all()
    try:
        for dev in ("gpu", "cpu"):
            runtime.set_device_pref(dev)
            _unload()
            if "clip" in wanted:  # load it here: a request would only start loading it in the background
                clip_model((wanted["clip"] or {}).get("model") or DEFAULT_CLIP_MODEL)
            analyze(img, wanted, "bench", {"model_ids": {}})  # the first one warms up
            start = time.perf_counter()
            for _ in range(3):
                analyze(img, wanted, "bench", {"model_ids": {}})
            runtime.put_speed(dev, (time.perf_counter() - start) * 1000 / 3)
    finally:
        runtime.set_device_pref(pref)
        _unload()
        _slots.give_back()
        release_memory()
    return get_config()


@app.post("/predict", dependencies=[Depends(check_token)])
def predict(image: UploadFile | None = File(None), tasks: str = Form(...)) -> dict:
    try:
        wanted = json.loads(tasks)
    except json.JSONDecodeError as e:
        raise HTTPException(status_code=400, detail=f"tasks is not valid JSON: {e}") from e
    unknown = set(wanted) - {"face", "clip", "clip.text", "ocr"}
    if unknown:
        raise HTTPException(status_code=400, detail=f"Unsupported task: {', '.join(sorted(unknown))}")

    result: dict = {"model_ids": {}}
    if "clip.text" in wanted:
        opts = wanted["clip.text"] or {}
        texts = opts.get("texts") or ([opts["text"]] if opts.get("text") else [])
        if not texts or len(texts) > MAX_TEXTS or not all(isinstance(t, str) for t in texts):
            raise HTTPException(status_code=400, detail=f"clip.text needs text or 1–{MAX_TEXTS} texts")
        name = opts.get("model") or DEFAULT_CLIP_MODEL
        start = time.perf_counter()
        vectors = ready_clip(name).texts(texts)
        result["clip.text"] = {"embeddings": vectors, "embedding": vectors[0]}
        result["model_ids"]["clip"] = name
        log.info("clip.text %d texts, %.0f ms", len(texts), (time.perf_counter() - start) * 1000)
    if not {"face", "clip", "ocr"} & set(wanted):
        return result
    if image is None:
        raise HTTPException(status_code=400, detail="face, clip and ocr need an image")

    data = image.file.read(MAX_IMAGE_BYTES + 1)
    if len(data) > MAX_IMAGE_BYTES:
        raise HTTPException(status_code=413, detail="Image is too large")
    if not data:
        raise HTTPException(status_code=400, detail="The image is empty")
    img = cv2.imdecode(np.frombuffer(data, np.uint8), cv2.IMREAD_COLOR)
    if img is None:
        raise HTTPException(status_code=400, detail="The image could not be decoded")

    result["image"] = {"width": img.shape[1], "height": img.shape[0]}
    with _slots:
        analyze(img, wanted, image.filename, result)
    return result


def analyze(img: np.ndarray, wanted: dict, filename: str | None, result: dict) -> None:
    if "face" in wanted:
        opts = wanted["face"] or {}
        name = opts.get("model") or DEFAULT_FACE_MODEL
        start = time.perf_counter()
        model = face_model(name)
        faces = model.analyze(img, float(opts.get("min_score", 0.5)))
        result["face"] = [f.__dict__ for f in faces]
        result["model_ids"]["face"] = name
        log.info("face %s: %d faces, %.0f ms", filename, len(faces), (time.perf_counter() - start) * 1000)
    if "clip" in wanted:
        opts = wanted["clip"] or {}
        name = opts.get("model") or DEFAULT_CLIP_MODEL
        start = time.perf_counter()
        model = ready_clip(name)
        result["clip"] = {"embedding": model.image(img)}
        result["model_ids"]["clip"] = name
        log.info("clip %s: %.0f ms", filename, (time.perf_counter() - start) * 1000)
    if "ocr" in wanted:
        from .ocr import MODEL_ID

        start = time.perf_counter()
        result["ocr"] = ocr_model().read(img)
        result["model_ids"]["ocr"] = MODEL_ID
        ms = (time.perf_counter() - start) * 1000
        log.info("ocr %s: %d chars, %.0f ms", filename, len(result["ocr"]["text"]), ms)
