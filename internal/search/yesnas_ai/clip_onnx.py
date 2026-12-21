"""Semantic search, ONNX build: computes the same vectors as clip.py (PyTorch) without needing PyTorch or transformers
(the Docker image shrinks from several GB to a few hundred MB, and it runs on a Raspberry Pi or N100).
The model is exported from Chinese-CLIP with scripts/export_clip_onnx.py and placed in <model dir>/<model>-onnx/.

Preprocessing is the same as Chinese-CLIP: the image is resized straight to 224×224 (bicubic, no cropping) and normalized with the mean and variance in meta.json;
text uses BERT tokenization (one token per Chinese character, lowercased), with [CLS] and [SEP] added at the ends and padded to 52.
"""

from __future__ import annotations

import json
import logging
import threading
from pathlib import Path

import cv2
import numpy as np
from PIL import Image
from tokenizers import BertWordPieceTokenizer, Tokenizer

from .models import onnx_dir
from .runtime import cpu_count, onnx_session, providers, threads

log = logging.getLogger(__name__)


class ClipOnnx:
    def __init__(self, name: str):
        directory = onnx_dir(name)
        meta = json.loads((directory / "meta.json").read_text())
        self.name = name
        self.dim = meta["dim"]
        self.size = tuple(meta["image_size"])  # height, width
        self.mean = np.array(meta["mean"], np.float32).reshape(3, 1, 1)
        self.std = np.array(meta["std"], np.float32).reshape(3, 1, 1)
        self.text_len = meta["text_len"]
        # CoreML cannot run a model this large (it loads, but fails when computing); to use the GPU on a Mac, go through PyTorch MPS (see app.load_clip)
        self.visual = onnx_session(directory / "visual.onnx", skip=("CoreMLExecutionProvider",))
        self.device = "cpu" if self.visual.get_providers()[0] == "CPUExecutionProvider" else "gpu"
        self.lock = threading.Lock()
        self.load_text(directory, meta)
        log.info("CLIP model %s loaded (ONNX, %s, %d dims)", name, self.visual.get_providers()[0], self.dim)

    def load_text(self, directory: Path, meta: dict) -> None:
        self.text = onnx_session(directory / "text.onnx", skip=("CoreMLExecutionProvider",))
        self.tokenizer = BertWordPieceTokenizer(
            str(directory / "vocab.txt"), clean_text=True, handle_chinese_chars=True, strip_accents=None, lowercase=True
        )
        self.tokenizer.enable_truncation(self.text_len)
        self.tokenizer.enable_padding(length=self.text_len, pad_id=0, pad_token="[PAD]")

    def pixels(self, bgr: np.ndarray) -> np.ndarray:
        """OpenCV BGR image → [1, 3, 224, 224], same as ChineseCLIPProcessor (PIL bicubic resize)"""
        pil = Image.fromarray(cv2.cvtColor(bgr, cv2.COLOR_BGR2RGB))
        h, w = self.size
        arr = np.asarray(pil.resize((w, h), Image.BICUBIC), np.float32) / 255.0
        return ((arr.transpose(2, 0, 1) - self.mean) / self.std)[None].astype(np.float32)

    def image(self, bgr: np.ndarray) -> list[float]:
        with self.lock:
            out = self.visual.run(None, {"pixel_values": self.pixels(bgr)})[0]
        return _normalize(out)[0]

    def tokens(self, texts: list[str]) -> dict[str, np.ndarray]:
        enc = self.tokenizer.encode_batch(texts)
        ids = np.array([e.ids for e in enc], np.int64)
        mask = np.array([e.attention_mask for e in enc], np.int64)
        return {"input_ids": ids, "attention_mask": mask, "token_type_ids": np.zeros_like(ids)}

    def texts(self, texts: list[str]) -> list[list[float]]:
        with self.lock:
            out = self.text.run(None, self.tokens(texts))[0]
        return _normalize(out)


class ClipstralOnnx(ClipOnnx):
    """Clipstral: one model for text in every language. The image is resized straight to 224×224 by area averaging;
    text is one sentence at a time, ended with the end-of-sentence token and not padded, so short ones are fast. The text half is compressed to 8 bits, which only the CPU runs well"""

    def load_text(self, directory: Path, meta: dict) -> None:
        # someone is waiting for the search: use at least half the cores, rather than the few that background recognition gets
        cores = max(threads(), cpu_count() // 2)
        self.text = onnx_session(directory / "text.onnx", skip=tuple(p for p in providers() if p != "CPUExecutionProvider"), cores=cores)
        self.tokenizer = Tokenizer.from_file(str(directory / meta["tokenizer"]))
        self.end = meta["end_id"]

    def pixels(self, bgr: np.ndarray) -> np.ndarray:
        h, w = self.size
        rgb = cv2.resize(cv2.cvtColor(bgr, cv2.COLOR_BGR2RGB), (w, h), interpolation=cv2.INTER_AREA)
        arr = rgb.astype(np.float32).transpose(2, 0, 1) / 255.0
        return ((arr - self.mean) / self.std)[None].astype(np.float32)

    def tokens(self, text: str) -> np.ndarray:
        ids = [i for i in self.tokenizer.encode(text).ids if i != self.end][: self.text_len - 1]
        return np.array([[*ids, self.end]], np.int64)

    def texts(self, texts: list[str]) -> list[list[float]]:
        out = []
        for text in texts:
            with self.lock:  # taken anew for each one, so images get their turn in between
                out.append(self.text.run(None, {"input_ids": self.tokens(text)})[0])
        return _normalize(np.concatenate(out))


def _normalize(v: np.ndarray) -> list[list[float]]:
    v = v.astype(np.float32)
    return (v / np.linalg.norm(v, axis=-1, keepdims=True)).tolist()
