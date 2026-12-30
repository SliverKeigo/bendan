import base64
import io
import os
import threading
import urllib.request
from pathlib import Path
from typing import List

import numpy as np
import onnxruntime as ort
from fastapi import FastAPI, HTTPException
from PIL import Image
from pydantic import BaseModel
from rapidocr_onnxruntime import RapidOCR
from tokenizers import Tokenizer

CACHE_DIR = Path(os.getenv("MODEL_CACHE_DIR", "/cache")) / "bge-small-zh-v1.5"
HF_ENDPOINTS = [
    os.getenv("HF_ENDPOINT", "https://hf-mirror.com").rstrip("/"),
    "https://huggingface.co",
]
MODEL_FILES = {
    "tokenizer.json": "BAAI/bge-small-zh-v1.5/resolve/main/tokenizer.json",
    "model.onnx": "Xenova/bge-small-zh-v1.5/resolve/main/onnx/model_quantized.onnx",
}


def download_file(rel_url: str, dest: Path) -> None:
    if dest.exists() and dest.stat().st_size > 1024:
        return
    dest.parent.mkdir(parents=True, exist_ok=True)
    tmp = dest.with_suffix(dest.suffix + ".tmp")
    last_err = None
    for base in HF_ENDPOINTS:
        url = f"{base}/{rel_url}"
        try:
            req = urllib.request.Request(url, headers={"User-Agent": "bendan-ai/1.0"})
            with urllib.request.urlopen(req, timeout=120) as resp, open(tmp, "wb") as out:
                while True:
                    chunk = resp.read(256 * 1024)
                    if not chunk:
                        break
                    out.write(chunk)
            tmp.replace(dest)
            return
        except Exception as exc:
            last_err = exc
            if tmp.exists():
                tmp.unlink(missing_ok=True)
    raise RuntimeError(f"failed to download {rel_url}: {last_err}")


class Embedder:
    def __init__(self) -> None:
        for fname, rel in MODEL_FILES.items():
            download_file(rel, CACHE_DIR / fname)
        self.tokenizer = Tokenizer.from_file(str(CACHE_DIR / "tokenizer.json"))
        self.tokenizer.enable_truncation(max_length=128)
        self.tokenizer.enable_padding(pad_id=0, pad_token="[PAD]")

        opts = ort.SessionOptions()
        opts.intra_op_num_threads = int(os.getenv("ORT_THREADS", "2"))
        opts.inter_op_num_threads = 1
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        self.session = ort.InferenceSession(
            str(CACHE_DIR / "model.onnx"),
            sess_options=opts,
            providers=["CPUExecutionProvider"],
        )
        self.input_names = {inp.name for inp in self.session.get_inputs()}
        self.lock = threading.Lock()

    def encode(self, texts: List[str]) -> List[List[float]]:
        if not texts:
            return []
        with self.lock:
            encodings = self.tokenizer.encode_batch(texts)
            input_ids = np.array([e.ids for e in encodings], dtype=np.int64)
            attention_mask = np.array([e.attention_mask for e in encodings], dtype=np.int64)
            feeds = {"input_ids": input_ids, "attention_mask": attention_mask}
            if "token_type_ids" in self.input_names:
                feeds["token_type_ids"] = np.zeros_like(input_ids, dtype=np.int64)
            outputs = self.session.run(None, feeds)
        # BGE-small-zh uses CLS token pooling + L2 normalization.
        cls = outputs[0][:, 0, :].astype(np.float32)
        norms = np.linalg.norm(cls, axis=1, keepdims=True)
        norms = np.maximum(norms, 1e-12)
        cls = cls / norms
        return cls.tolist()


embedder: Embedder | None = None
ocr_engine: RapidOCR | None = None
ocr_lock = threading.Lock()

app = FastAPI(title="bendan-ai")


@app.on_event("startup")
def startup() -> None:
    global embedder, ocr_engine
    embedder = Embedder()
    ocr_engine = RapidOCR()


class EmbedRequest(BaseModel):
    texts: List[str]


class OCRRequest(BaseModel):
    image_base64: str


@app.get("/health")
def health():
    return {"ok": True, "embed_ready": embedder is not None, "ocr_ready": ocr_engine is not None}


@app.post("/embed")
def embed(req: EmbedRequest):
    if embedder is None:
        raise HTTPException(status_code=503, detail="embedder not ready")
    if len(req.texts) > 64:
        raise HTTPException(status_code=400, detail="too many texts (max 64)")
    return {"embeddings": embedder.encode(req.texts)}


@app.post("/ocr")
def ocr(req: OCRRequest):
    if ocr_engine is None:
        raise HTTPException(status_code=503, detail="ocr not ready")
    try:
        raw = base64.b64decode(req.image_base64)
        img = Image.open(io.BytesIO(raw)).convert("RGB")
        arr = np.array(img)
    except Exception as exc:
        raise HTTPException(status_code=400, detail=f"invalid image: {exc}")

    with ocr_lock:
        result, _ = ocr_engine(arr)
    if not result:
        return {"text": ""}
    lines = []
    for item in result:
        if len(item) >= 3:
            text, score = str(item[1]).strip(), float(item[2])
            if text and score >= 0.55:
                lines.append(text)
    return {"text": " ".join(lines)}
