"""Download and caching of model files.

Models are not kept in the code repo or the image; on first use they are downloaded from the official address into the cache directory (YESNAS_AI_MODEL_DIR, default ~/.cache/yesnas-ai/models)
and used directly afterwards. You can also click Download in the web settings first (see /models/{id}/download in app.py); the download progress is in progress().
Downloads are written to a temporary file first and moved into place only after a complete download and successful extraction, so an interruption leaves no broken file.
"""

from __future__ import annotations

import hashlib
import importlib.util
import json
import logging
import os
import shutil
import tempfile
import threading
import time
import urllib.request
import zipfile
from collections.abc import Callable
from pathlib import Path

log = logging.getLogger(__name__)

MODEL_DIR = Path(os.environ.get("YESNAS_AI_MODEL_DIR", Path.home() / ".cache" / "yesnas-ai" / "models"))

# Models are only downloaded when asked to (they are hundreds of MB to several GB): until then a request that needs one gets "not downloaded yet",
# so a model the user deleted does not come back by itself. With YESNAS_AI_AUTO_DOWNLOAD=1 the first request downloads it.
AUTO_DOWNLOAD = os.environ.get("YESNAS_AI_AUTO_DOWNLOAD", "0") == "1"


class ModelMissing(Exception):
    """The model is not downloaded yet and automatic download is not allowed"""


def storage() -> dict:
    """Where the models are: dir is the directory; mounted is whether it is a directory mounted into the container (it survives container rebuilds), None when not in a Linux container"""
    mounted = None
    try:
        points = {line.split()[4] for line in Path("/proc/self/mountinfo").read_text().splitlines()}
        mounted = any(str(p) in points for p in (MODEL_DIR, *MODEL_DIR.parents) if str(p) != "/")
    except OSError:
        pass
    return {"dir": str(MODEL_DIR), "mounted": mounted}


# InsightFace model packs. License: non-commercial use only (see "Model licenses" in the README)
INSIGHTFACE_PACKS = {
    "antelopev2": "https://github.com/deepinsight/insightface/releases/download/v0.7/antelopev2.zip",
    "buffalo_l": "https://github.com/deepinsight/insightface/releases/download/v0.7/buffalo_l.zip",
}

# Chinese-CLIP: model ID → repository on Hugging Face; vector dimensions: H/14 is 1024, L/14 is 768, B/16 is 512
CLIP_REPOS = {
    "chinese-clip-vit-h-14": "OFA-Sys/chinese-clip-vit-huge-patch14",
    "chinese-clip-vit-l-14": "OFA-Sys/chinese-clip-vit-large-patch14",
    "chinese-clip-vit-b-16": "OFA-Sys/chinese-clip-vit-base-patch16",
}

# Models that exist only as an ONNX build: model ID → repository on Hugging Face. Clipstral (Mistral AI, Apache 2.0) understands text in every language; 1024 dimensions
ONNX_ONLY = {"clipstral-1b": "i-dj/clipstral-onnx"}

CLIP_MODELS = [*ONNX_ONLY, *CLIP_REPOS]

# CATALOG lists the models shown in the web settings: size is the approximate download size (MB); the actual size applies when downloading
CATALOG = [
    {"id": "antelopev2", "kind": "face", "label": "Face recognition · High accuracy", "size_mb": 344},
    {"id": "buffalo_l", "kind": "face", "label": "Face recognition · Standard", "size_mb": 281},
    {"id": "chinese-clip-vit-h-14", "kind": "clip", "label": "Semantic search · High accuracy (H/14)", "size_mb": 3900},
    {"id": "clipstral-1b", "kind": "clip", "label": "Semantic search · Multilingual (Clipstral 1B)", "size_mb": 2520},
    {"id": "chinese-clip-vit-l-14", "kind": "clip", "label": "Semantic search · Balanced (L/14)", "size_mb": 1630},
    {"id": "chinese-clip-vit-b-16", "kind": "clip", "label": "Semantic search · Lightweight (B/16)", "size_mb": 750},
]

# Download progress: model ID → {"state": downloading / done / error, "done": bytes downloaded, "total": total bytes, "error": error message}
_progress: dict[str, dict] = {}
_progress_lock = threading.Lock()
_download_locks: dict[str, threading.Lock] = {name: threading.Lock() for name in [*INSIGHTFACE_PACKS, *CLIP_MODELS]}


def progress(name: str) -> dict | None:
    with _progress_lock:
        p = _progress.get(name)
        return dict(p) if p else None


def _report(name: str, **fields) -> None:
    with _progress_lock:
        _progress.setdefault(name, {"state": "downloading", "done": 0, "total": 0, "error": ""}).update(fields)


def downloaded(name: str) -> bool:
    if name in INSIGHTFACE_PACKS:
        target = MODEL_DIR / name
        return target.is_dir() and any(target.glob("*.onnx"))
    if name in CLIP_MODELS:
        # the ONNX build is enough; with PyTorch installed the original works too
        return has_onnx(name) or (has_torch() and has_hf(name))
    raise KeyError(name)


def start_download(name: str, original: bool = False) -> None:
    """Download a model in the background (not repeated if already downloading); see progress(name) for progress.
    Semantic search downloads the ONNX build by default; with original it downloads the original model (with PyTorch installed and a GPU, running on PyTorch is faster)"""
    if name not in _download_locks:
        raise KeyError(name)
    if downloaded(name):
        return
    p = progress(name)
    if p and p["state"] == "downloading":
        return
    _report(name, state="downloading", done=0, total=0, error="")

    def run() -> None:
        try:
            if name in INSIGHTFACE_PACKS:
                insightface_pack(name, download=True)
            elif original:
                hf_model(name, CLIP_REPOS[name], download=True)
            else:
                onnx_model(name, download=True)
            give_to_owner()
        except Exception as e:  # network down or disk full: record it for the web UI, and clicking again retries (the download source is picked again on retry)
            log.exception("downloading model %s failed", name)
            forget_endpoint()
            _report(name, state="error", error=str(e))

    threading.Thread(target=run, daemon=True).start()


def give_to_owner() -> None:
    """When running as root in a container, hand the downloaded model files to the owner of the model directory (the user on the host who created it),
    otherwise a normal user on the host cannot delete these files (when uninstalling or freeing space). Nothing to do when not root or when the directory itself belongs to root"""
    if os.name != "posix" or os.geteuid() != 0:
        return
    try:
        st = MODEL_DIR.stat()
    except OSError:
        return
    if st.st_uid == 0:
        return
    for root, dirs, files in os.walk(MODEL_DIR):
        for n in [root, *(os.path.join(root, d) for d in dirs), *(os.path.join(root, f) for f in files)]:
            try:
                if os.lstat(n).st_uid != st.st_uid:
                    os.lchown(n, st.st_uid, st.st_gid)
            except OSError:  # network shares, USB sticks and the like where ownership cannot be changed: skip it
                pass


def delete(name: str) -> None:
    """Delete downloaded model files (both the ONNX build and the original), only to free disk space; they can be downloaded again. Cannot delete while downloading"""
    if name not in _download_locks:
        raise KeyError(name)
    if not _download_locks[name].acquire(blocking=False):
        raise RuntimeError("Downloading; it can be deleted only after the download finishes")
    try:
        for d in (MODEL_DIR / name, onnx_dir(name)):
            if d.exists():
                shutil.rmtree(d)
        with _progress_lock:
            _progress.pop(name, None)
        log.info("deleted model %s", name)
    finally:
        _download_locks[name].release()


def insightface_pack(name: str, download: bool = AUTO_DOWNLOAD) -> Path:
    """Return the directory of the extracted InsightFace model pack, downloading it first if missing (raises ModelMissing when download is False)"""
    target = MODEL_DIR / name
    with _download_locks[name]:
        if downloaded(name):
            return target
        if not download:
            raise ModelMissing(name)
        url = INSIGHTFACE_PACKS[name]
        MODEL_DIR.mkdir(parents=True, exist_ok=True)
        log.info("downloading model %s: %s", name, url)
        _report(name, state="downloading", error="")
        with tempfile.TemporaryDirectory(dir=MODEL_DIR) as tmp:
            archive = Path(tmp) / f"{name}.zip"
            _download(url, archive, lambda done, size: _report(name, done=done, total=size))
            unpacked = Path(tmp) / "unpacked"
            with zipfile.ZipFile(archive) as z:
                z.extractall(unpacked)
            # some packs have an extra directory of the same name
            onnx = next(unpacked.rglob("*.onnx"), None)
            if onnx is None:
                raise RuntimeError(f"Model pack {name} has no .onnx file")
            if target.exists():
                shutil.rmtree(target)
            shutil.move(str(onnx.parent), target)
        _report(name, state="done")
        log.info("model %s ready: %s", name, target)
        return target


def _download(url: str, dest: Path, on_progress: Callable[[int, int], None], start: int = 0) -> None:
    """Download to dest, reporting progress every 1 MB (start is how much earlier files have already downloaded, added up in the report)"""
    with urllib.request.urlopen(url, timeout=60) as resp, open(dest, "wb") as out:
        size = int(resp.headers.get("Content-Length") or 0)
        done = 0
        last = 0
        while chunk := resp.read(1 << 20):
            out.write(chunk)
            done += len(chunk)
            on_progress(start + done, size)
            if size and done - last >= size // 10:
                last = done
                log.info("  %s %d%% (%d / %d MB)", dest.name, done * 100 // size, done >> 20, size >> 20)


# The ONNX build of semantic search (see clip_onnx.py, exported by scripts/export_clip_onnx.py) is placed in <model dir>/<model>-onnx/,
# and meta.json lists the other files with their sizes and SHA-256.
# It is downloaded from ONNX_REPO on Hugging Face (<model>/meta.json, then the files one by one).
# huggingface.co and the China mirror hf-mirror.com are chosen automatically: both are tried at once, and the faster of those reachable is used (see endpoint()).
# YESNAS_AI_ONNX_URL can point to another address (<address>/<model>/<file>), for example one on your own LAN
ONNX_REPO = os.environ.get("YESNAS_AI_ONNX_REPO", "i-dj/chinese-clip-onnx")
ONNX_URL = os.environ.get("YESNAS_AI_ONNX_URL", "").rstrip("/")
HF_ENDPOINTS = ("https://huggingface.co", "https://hf-mirror.com")
PROBE_BYTES = 256 << 10  # how much to download from each source when measuring speed
_endpoint_cache: tuple[float, str] | None = None
_endpoint_lock = threading.Lock()


def _probe(base: str) -> float | None:
    """Download a small piece of a model file from base and return how many seconds it took; None if unreachable or on error"""
    url = f"{base}/{ONNX_REPO}/resolve/main/chinese-clip-vit-b-16/meta.json"
    start = time.monotonic()
    try:
        with urllib.request.urlopen(url, timeout=6) as resp:
            meta = json.loads(resp.read())
        # then download a range of a large file to see the real download speed (meta.json is too small and only shows latency)
        big = max(meta.get("sizes", {}).items(), key=lambda kv: kv[1], default=(None, 0))[0]
        if big:
            req = urllib.request.Request(
                f"{base}/{ONNX_REPO}/resolve/main/chinese-clip-vit-b-16/{big}",
                headers={"Range": f"bytes=0-{PROBE_BYTES - 1}"},
            )
            with urllib.request.urlopen(req, timeout=10) as resp:
                while resp.read(1 << 16):
                    pass
    except (OSError, ValueError):
        return None
    return time.monotonic() - start


def endpoint() -> str:
    """Where to download Hugging Face models from: try huggingface.co and hf-mirror.com at once and use the one that is reachable and fast (the result is remembered for 10 minutes;
    forget_endpoint() clears it when a download fails, so the next one tries again). If neither is reachable, huggingface.co is used and the download reports the reason"""
    global _endpoint_cache
    with _endpoint_lock:
        if _endpoint_cache and time.monotonic() - _endpoint_cache[0] < 600:
            return _endpoint_cache[1]
        results: dict[str, float | None] = {}
        threads = [
            threading.Thread(target=lambda b=b: results.__setitem__(b, _probe(b)), daemon=True) for b in HF_ENDPOINTS
        ]
        for t in threads:
            t.start()
        for t in threads:
            t.join(20)
        ok = {b: t for b, t in results.items() if t is not None}
        chosen = min(ok, key=ok.__getitem__) if ok else HF_ENDPOINTS[0]
        _endpoint_cache = (time.monotonic(), chosen)
        log.info(
            "downloading models from %s (speed test: %s)",
            chosen,
            {b: (f"{t:.1f}s" if t else "unreachable") for b, t in results.items()},
        )
        return chosen


def forget_endpoint() -> None:
    global _endpoint_cache
    with _endpoint_lock:
        _endpoint_cache = None


def onnx_base(name: str) -> str:
    if ONNX_URL:
        return f"{ONNX_URL}/{name}"
    return f"{endpoint()}/{ONNX_ONLY.get(name, ONNX_REPO)}/resolve/main/{name}"


def onnx_dir(name: str) -> Path:
    return MODEL_DIR / f"{name}-onnx"


def has_onnx(name: str) -> bool:
    meta = onnx_dir(name) / "meta.json"
    if not meta.is_file():
        return False
    try:
        files = json.loads(meta.read_text()).get("files", [])
    except ValueError:
        return False
    return bool(files) and all((onnx_dir(name) / f).is_file() for f in files)


def _sha256(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 24), b""):
            h.update(chunk)
    return h.hexdigest()


def has_torch() -> bool:
    """PyTorch installed (uv sync --extra torch): the original Hugging Face model can be used directly, faster on a Mac or NVIDIA GPU"""
    return importlib.util.find_spec("torch") is not None and importlib.util.find_spec("transformers") is not None


def has_hf(name: str) -> bool:
    return all((MODEL_DIR / name / f).is_file() for f in HF_FILES)


def onnx_model(name: str, download: bool = AUTO_DOWNLOAD) -> Path:
    """Return the directory of the ONNX build, downloading it from YESNAS_AI_ONNX_URL if missing"""
    target = onnx_dir(name)
    with _download_locks[name]:
        if has_onnx(name):
            return target
        if not download:
            raise ModelMissing(name)
        base = onnx_base(name)
        target.mkdir(parents=True, exist_ok=True)
        with urllib.request.urlopen(f"{base}/meta.json", timeout=60) as resp:
            meta_raw = resp.read()
        meta = json.loads(meta_raw)
        files, sizes, hashes = meta.get("files", []), meta.get("sizes", {}), meta.get("sha256", {})
        total = sum(sizes.values())
        done = sum(sizes.get(f, 0) for f in files if (target / f).is_file())
        _report(name, state="downloading", done=done, total=total, error="")
        log.info("downloading model %s (ONNX): %s", name, base)
        for f in files:
            if (target / f).is_file():
                continue
            part = target / f"{f}.part"
            _download(f"{base}/{f}", part, lambda d, _t: _report(name, done=d, total=total), start=done)
            if f in hashes and _sha256(part) != hashes[f]:
                part.unlink()
                raise RuntimeError(f"{f} was not downloaded completely (checksum mismatch); try downloading again")
            part.rename(target / f)
            done += sizes.get(f, 0)
        (target / "meta.json").write_bytes(meta_raw)  # write meta.json last: the download counts as complete only when it exists
        _report(name, state="done", done=total, total=total)
        log.info("model %s ready: %s", name, target)
        return target


# Hugging Face models (Chinese-CLIP): only the few files transformers needs to load are downloaded
HF_FILES = ["config.json", "preprocessor_config.json", "vocab.txt", "pytorch_model.bin"]


def hf_model(name: str, repo: str, download: bool = AUTO_DOWNLOAD) -> Path:
    """Return the directory of the downloaded Hugging Face model (MODEL_DIR/<name>), downloading it first if missing. Each file is written to .part first and renamed when finished,
    so an interruption leaves no broken file; files already downloaded are not downloaded again. When HF_ENDPOINT is set (for example a China mirror), downloads come from there"""
    target = MODEL_DIR / name
    with _download_locks[name]:
        if has_hf(name):
            return target
        if not download:
            raise ModelMissing(name)
        from huggingface_hub import get_hf_file_metadata, hf_hub_url

        log.info("downloading model %s: huggingface.co/%s (several GB, this takes a while)", name, repo)
        target.mkdir(parents=True, exist_ok=True)
        files = [(f, hf_hub_url(repo, f, endpoint=endpoint())) for f in HF_FILES]
        sizes = {f: get_hf_file_metadata(url).size or 0 for f, url in files}
        total = sum(sizes.values())
        done = sum(sizes[f] for f, _ in files if (target / f).is_file())
        _report(name, state="downloading", done=done, total=total, error="")
        for f, url in files:
            if (target / f).is_file():
                continue
            part = target / f"{f}.part"
            _download(url, part, lambda d, _t: _report(name, done=d, total=total), start=done)
            part.rename(target / f)
            done += sizes[f]
        _report(name, state="done", done=total, total=total)
        log.info("model %s ready: %s", name, target)
        return target
