# The call centre's voice: turns prompt text into 8 kHz telephone audio with Piper (offline neural text-to-speech).
FROM python:3.12-slim AS build
RUN pip install --no-cache-dir --target /opt/py piper-tts==1.3.0 numpy
ADD --chmod=444 https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US/lessac/medium/en_US-lessac-medium.onnx /voices/en_US-lessac-medium.onnx
ADD --chmod=444 https://huggingface.co/rhasspy/piper-voices/resolve/main/en/en_US/lessac/medium/en_US-lessac-medium.onnx.json /voices/en_US-lessac-medium.onnx.json

FROM python:3.12-slim
COPY --from=build /opt/py /opt/py
COPY --from=build /voices /voices
COPY server.py /app/server.py
ENV PYTHONPATH=/opt/py VOICE=/voices/en_US-lessac-medium.onnx ADDR=127.0.0.1 PORT=8097
USER 65532:65532
CMD ["python", "/app/server.py"]
