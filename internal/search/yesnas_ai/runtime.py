"""Runtime settings of the AI service, changed in the web settings and stored in runtime.json in the model directory, so they survive a restart.

device: compute on GPU or CPU
  auto: use a GPU if there is one (NVIDIA CUDA, MPS / CoreML on Apple silicon, OpenVINO on Intel integrated graphics), otherwise the CPU;
  gpu: same as auto, except the web UI shows that the user explicitly chose GPU (still CPU when there is no GPU);
  cpu: use only the CPU, leaving the GPU to other programs, or for when the GPU has problems.
  After a change, loaded models are unloaded and reloaded with the new settings next time.
parallel: how many photos are computed at once (face, semantic and text each on their own), 0 is auto: 3 with a GPU; with only a CPU it depends on cores and memory,
  3 for 12 cores and 16 GB or more, 2 for 8 cores and 8 GB or more, 1 for anything smaller (Raspberry Pi, N100), one photo at a time so they do not compete for CPU and memory.
threads: how many threads each model uses when computing on the CPU, 0 is auto: cores minus one (leaving one core for the album app), divided evenly by the number computed at once.
  After threads, parallel or device change, loaded models are unloaded and reloaded with the new settings next time.

Cores and memory follow the container limits (cpus and mem_limit in docker compose), or the whole machine when there are none.
"""

from __future__ import annotations

import json
import logging
import os
import threading
from pathlib import Path

from .models import MODEL_DIR

log = logging.getLogger(__name__)

DEVICES = ("auto", "gpu", "cpu")
_path = MODEL_DIR / "runtime.json"
_lock = threading.Lock()
_settings: dict | None = None


def _load() -> dict:
    global _settings
    if _settings is None:
        try:
            _settings = json.loads(_path.read_text())
        except (OSError, ValueError):
            _settings = {}
        if _settings.get("device") not in DEVICES:
            _settings["device"] = "auto"
        _settings.pop("source", None)  # it used to be possible to choose where to download models from; now it is picked automatically
        for key in ("threads", "parallel"):
            t = _settings.get(key)
            if not isinstance(t, int) or isinstance(t, bool) or t < 0:
                _settings[key] = 0
    return _settings


def _set(key: str, value, allowed: tuple[str, ...] | None) -> None:
    if allowed is not None and value not in allowed:
        raise ValueError(f"{key} must be one of {', '.join(allowed)}")
    with _lock:
        s = _load()
        s[key] = value
        MODEL_DIR.mkdir(parents=True, exist_ok=True)
        _path.write_text(json.dumps(s))
    log.info("%s set to %s", key, value)


def device_pref() -> str:
    with _lock:
        return _load()["device"]


def set_device_pref(device: str) -> None:
    _set("device", device, DEVICES)


def cpu_only() -> bool:
    return device_pref() == "cpu"


def threads_pref() -> int:
    """Thread count from the settings, 0 is auto"""
    with _lock:
        return _load()["threads"]


def set_threads_pref(n: int) -> None:
    if not isinstance(n, int) or isinstance(n, bool) or n < 0 or n > cpu_count():
        raise ValueError(f"threads must be an integer from 0 (auto) to {cpu_count()}")
    _set("threads", n, None)


MAX_PARALLEL = 3
GB = 1 << 30

# Whether a usable GPU exists, hooked up by app.py after startup (it depends on the PyTorch and ONNX Runtime acceleration backends, which are checked there)
gpu_usable = lambda: False  # noqa: E731 —— replaced by the real detection after app.py starts


def parallel_pref() -> int:
    with _lock:
        return _load()["parallel"]


def set_parallel_pref(n: int) -> None:
    if not isinstance(n, int) or isinstance(n, bool) or n < 0 or n > MAX_PARALLEL:
        raise ValueError(f"parallel must be an integer from 0 (auto) to {MAX_PARALLEL}")
    _set("parallel", n, None)


def auto_parallel() -> int:
    """Automatic number computed at once: 3 with a GPU; with only a CPU it depends on cores and memory"""
    if not cpu_only() and gpu_usable():
        return MAX_PARALLEL
    cpus, mem = cpu_count(), memory()["total"] or 0
    if cpus >= 12 and mem >= 16 * GB:
        return 3
    if cpus >= 8 and mem >= 8 * GB:
        return 2
    return 1


def parallel() -> int:
    return parallel_pref() or auto_parallel()


def auto_threads() -> int:
    """Automatic thread count: cores minus one (at least 1), divided evenly by the number computed at once"""
    return max(1, (cpu_count() - 1) // parallel())


def threads() -> int:
    """Thread count in use now"""
    return threads_pref() or auto_threads()


def small_memory() -> bool:
    """Under 8 GB of memory (Raspberry Pi, N100 mini PC): unload models after 5 idle minutes and keep no ONNX memory pool"""
    total = memory()["total"]
    return bool(total) and total < 8 * GB


def unload_after() -> int:
    """Seconds of idleness after which a model is unloaded to free memory; it is loaded again when next needed (a few seconds). YESNAS_AI_UNLOAD_AFTER can change it, 0 means never unload.
    By default 5 minutes on machines with little memory and 30 minutes on larger ones"""
    env = os.environ.get("YESNAS_AI_UNLOAD_AFTER")
    if env is not None:
        try:
            return max(0, int(env))
        except ValueError:
            pass
    return 300 if small_memory() else 1800


# GPU priority: NVIDIA (CUDA), AMD (MIGraphX, older ROCm), Apple (CoreML), Intel (OpenVINO), and the CPU last.
# Each machine installs only one kind of onnxruntime (onnxruntime-gpu / -migraphx / -openvino / plain), which YesNAS picks by GPU at install time.
ORDER = [
    "CUDAExecutionProvider",
    "MIGraphXExecutionProvider",
    "ROCMExecutionProvider",
    "CoreMLExecutionProvider",
    "OpenVINOExecutionProvider",
    "CPUExecutionProvider",
]


def _openvino_gpu() -> bool:
    """Whether OpenVINO recognizes an Intel GPU: if not, it only runs on the CPU, slower than the plain CPU build, so better not to use it"""
    try:
        from onnxruntime.capi import _pybind_state as state

        return any(d.startswith("GPU") for d in state.get_available_openvino_device_ids())
    except Exception:  # noqa: BLE001 —— a driver that is not installed properly or missing permissions raises all kinds of errors, all treated as no GPU
        return False


def all_providers() -> list[str]:
    """The hardware acceleration usable on this machine, in ORDER priority, with the CPU last."""
    import onnxruntime as ort

    available = set(ort.get_available_providers())
    if "CUDAExecutionProvider" in available and hasattr(ort, "preload_dlls"):
        ort.preload_dlls()  # CUDA and cuDNN libraries installed by pip are not on the system path, so load them first
    if "OpenVINOExecutionProvider" in available and not _openvino_gpu():
        available.discard("OpenVINOExecutionProvider")
    return [p for p in ORDER if p in available]


def provider_options(name: str) -> dict:
    """Parameters each acceleration needs: OpenVINO runs on the CPU by default unless the GPU is specified"""
    if name == "OpenVINOExecutionProvider":
        return {"device_type": "GPU"}
    if name in ("CUDAExecutionProvider", "MIGraphXExecutionProvider", "ROCMExecutionProvider"):
        return {"device_id": "0"}
    return {}


def describe() -> str:
    """What is computing, for display on the web UI, such as Intel GPU · OpenVINO"""
    names = {
        "CUDAExecutionProvider": "NVIDIA GPU · CUDA",
        "MIGraphXExecutionProvider": "AMD GPU · MIGraphX",
        "ROCMExecutionProvider": "AMD GPU · ROCm",
        "CoreMLExecutionProvider": "Apple silicon · CoreML",
        "OpenVINOExecutionProvider": "Intel GPU · OpenVINO",
    }
    return names.get(providers()[0], "CPU")


_speed_path = MODEL_DIR / "timing.json"  # timed side by side by /bench
_speed: dict | None = None


def _speeds() -> dict:
    global _speed
    if _speed is None:
        try:
            _speed = {k: v for k, v in json.loads(_speed_path.read_text()).items() if k in ("gpu", "cpu") and isinstance(v, (int, float))}
        except (OSError, ValueError, AttributeError):
            _speed = {}
    return _speed


def put_speed(key: str, ms: float) -> None:
    """A measured time per image, replacing the average"""
    with _lock:
        s = _speeds()
        s[key] = round(ms, 1)
        try:
            MODEL_DIR.mkdir(parents=True, exist_ok=True)
            _speed_path.write_text(json.dumps(s))
        except OSError:
            pass


def speeds() -> dict:
    """Average milliseconds per image on the graphics card and on the CPU, for those measured"""
    with _lock:
        return dict(_speeds())


def providers() -> list[str]:
    """The ones to use now: only the CPU when the settings say CPU only"""
    return ["CPUExecutionProvider"] if cpu_only() else all_providers()


def onnx_session(path: Path, skip: tuple[str, ...] = (), cores: int = 0):
    """Load an ONNX model using the acceleration from providers() (minus those in skip); fall back to the CPU when the acceleration backend cannot handle the model."""
    import onnxruntime as ort

    use = [(p, provider_options(p)) for p in providers() if p not in skip]
    try:
        return ort.InferenceSession(str(path), session_options(cores), providers=use)
    except Exception as e:  # noqa: BLE001 —— each acceleration backend raises a different exception type on error, so always fall back to the CPU
        log.warning("loading %s with %s failed (%s), falling back to CPU", use, path.name, e)
        return ort.InferenceSession(str(path), session_options(cores), providers=["CPUExecutionProvider"])


def session_options(cores: int = 0):
    """ONNX Runtime session options: a model uses at most threads() threads (by default it uses all cores, and threads compete when several models compute together)"""
    import onnxruntime as ort

    opts = ort.SessionOptions()
    opts.intra_op_num_threads = cores or threads()
    opts.inter_op_num_threads = 1
    # The memory pool keeps the largest block it has used and never returns it, so turn it off on machines with little memory (slightly slower)
    opts.enable_cpu_mem_arena = not small_memory()
    return opts


def _read(path: str) -> str | None:
    try:
        return Path(path).read_text().strip()
    except OSError:
        return None


def cpu_count() -> int:
    """How many cores are usable: the smaller of the CPU affinity and the cgroup cpu.max (the docker cpus limit)"""
    try:
        n = len(os.sched_getaffinity(0))
    except AttributeError:  # not on macOS
        n = os.cpu_count() or 1
    quota = (_read("/sys/fs/cgroup/cpu.max") or "max").split()
    if quota and quota[0] != "max":
        try:
            period = int(quota[1]) if len(quota) > 1 else 100000
            n = min(n, max(1, -(-int(quota[0]) // period)))  # round up: cpus 1.5 counts as 2
        except ValueError:
            pass
    return max(1, n)


def memory() -> dict:
    """Memory (bytes): total is the usable total, available is what is free now. With a container mem_limit, the limit is used"""
    total = available = 0
    for line in (_read("/proc/meminfo") or "").splitlines():
        key, _, rest = line.partition(":")
        if key in ("MemTotal", "MemAvailable"):
            value = int(rest.split()[0]) * 1024
            if key == "MemTotal":
                total = value
            else:
                available = value
    if not total:  # macOS
        try:
            total = os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES")
        except (ValueError, OSError, AttributeError):
            pass
    limit = _read("/sys/fs/cgroup/memory.max")
    if limit and limit != "max":
        try:
            lim = int(limit)
            used = int(_read("/sys/fs/cgroup/memory.current") or 0)
            if not total or lim < total:
                total = lim
                available = max(0, lim - used) if not available else min(available, max(0, lim - used))
        except ValueError:
            pass
    return {"total": total, "available": available or None}
