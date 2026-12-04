"""Speaks prompt text as 8 kHz mono 16-bit WAV for Asterisk. POST /speak {"text": "..."} -> audio/wav. Loopback only."""
import io, json, os, wave
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
import onnxruntime
from piper import PiperVoice

onnxruntime.disable_telemetry_events()

VOICE = PiperVoice.load(os.environ["VOICE"])
RATE = 8000
MAX_TEXT = 2000


def speak(text):
    pcm = np.concatenate([np.frombuffer(c.audio_int16_bytes, dtype=np.int16) for c in VOICE.synthesize(text)]).astype(np.float32)
    src = VOICE.config.sample_rate
    kernel = max(1, round(src / RATE / 2) * 2 - 1)
    pcm = np.convolve(pcm, np.ones(kernel) / kernel, mode="same")  # soften what 8 kHz cannot carry
    out = np.interp(np.arange(0, len(pcm), src / RATE), np.arange(len(pcm)), pcm)
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(RATE)
        w.writeframes(np.clip(out, -32768, 32767).astype(np.int16).tobytes())
    return buf.getvalue()


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != "/speak":
            return self.send_error(404)
        try:
            n = int(self.headers.get("Content-Length", "0"))
            text = json.loads(self.rfile.read(min(n, 16384)))["text"].strip()
            if not 0 < len(text) <= MAX_TEXT:
                raise ValueError("text")
            body = speak(text)
        except Exception:
            return self.send_error(400)
        self.send_response(200)
        self.send_header("Content-Type", "audio/wav")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path != "/healthz":
            return self.send_error(404)
        self.send_response(204)
        self.end_headers()

    def log_message(self, *args):
        pass


ThreadingHTTPServer((os.environ["ADDR"], int(os.environ["PORT"])), Handler).serve_forever()
