# Parakeet speech-to-text for Phon (see server.py). The model is not baked in:
# compose mounts the sherpa-onnx parakeet-tdt-0.6b-v3 int8 files and the Silero
# VAD model read-only at /models.
FROM python:3.12-slim
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg \
    && rm -rf /var/lib/apt/lists/*
RUN pip install --no-cache-dir sherpa-onnx==2.0.4 numpy==2.5.5
RUN useradd -r -u 10001 parakeet
COPY server.py /app/server.py
USER parakeet
EXPOSE 8080
CMD ["python", "/app/server.py"]
