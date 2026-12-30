FROM python:3.11-slim

WORKDIR /app

ARG PIP_INDEX_URL=https://pypi.tuna.tsinghua.edu.cn/simple
RUN apt-get update && apt-get install -y --no-install-recommends libgomp1 libgl1 libglib2.0-0 \
    && rm -rf /var/lib/apt/lists/* \
    && pip install --no-cache-dir -i "${PIP_INDEX_URL}" \
       fastapi==0.115.8 \
       uvicorn==0.34.0 \
       numpy==1.26.4 \
       pillow==11.1.0 \
       onnxruntime==1.20.1 \
       tokenizers==0.21.0 \
       rapidocr-onnxruntime==1.4.4

COPY server.py /app/server.py
RUN mkdir -p /cache

ENV MODEL_CACHE_DIR=/cache \
    HF_ENDPOINT=https://hf-mirror.com \
    ORT_THREADS=2

EXPOSE 8099
CMD ["uvicorn", "server:app", "--host", "127.0.0.1", "--port", "8099", "--workers", "1", "--log-level", "warning"]
