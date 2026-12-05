#!/usr/bin/env python3
"""HTTPS proxy for the Veloverse Phone BLE Bridge (port 8443 -> 127.0.0.1:8765).

Android Chrome requires HTTPS for Web Bluetooth on LAN IPs. Run this script alongside
Veloverse.sh, then open the printed https://<LAN_IP>:8443 URL on your phone (accept the
one-time self-signed certificate warning) and tap "Pair" by Smart trainer.
"""

import http.server
import os
import socket
import ssl
import subprocess
import tempfile
import urllib.request

HTTPS_PORT = int(os.environ.get("VELOVERSE_HTTPS_PORT", "8443"))
UPSTREAM = os.environ.get("VELOVERSE_BRIDGE", "http://127.0.0.1:8765")


def lan_ip():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        s.connect(("8.8.8.8", 53))
        return s.getsockname()[0]
    except OSError:
        return "localhost"
    finally:
        s.close()


class Proxy(http.server.BaseHTTPRequestHandler):
    def _forward(self, method):
        length = int(self.headers.get("Content-Length", "0"))
        body = self.rfile.read(length) if length > 0 else None
        req = urllib.request.Request(
            UPSTREAM + self.path,
            data=body,
            method=method,
            headers={"Content-Type": self.headers.get("Content-Type", "application/json")},
        )
        try:
            with urllib.request.urlopen(req, timeout=3) as resp:
                data = resp.read()
                self.send_response(resp.status)
                for k, v in resp.headers.items():
                    if k.lower() in (
                        "content-type",
                        "cache-control",
                        "access-control-allow-origin",
                    ):
                        self.send_header(k, v)
                self.send_header("Content-Length", str(len(data)))
                self.end_headers()
                self.wfile.write(data)
        except Exception as e:
            msg = f"Veloverse bridge not running on {UPSTREAM}: {e}\n".encode()
            self.send_response(502)
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(msg)))
            self.end_headers()
            self.wfile.write(msg)

    def do_GET(self):
        self._forward("GET")

    def do_POST(self):
        self._forward("POST")

    def do_OPTIONS(self):
        self.send_response(204)
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
        self.send_header("Access-Control-Allow-Headers", "Content-Type")
        self.end_headers()

    def log_message(self, fmt, *args):
        pass


def main():
    ip = lan_ip()
    cert_dir = os.path.join(tempfile.gettempdir(), "veloverse_bridge_tls")
    os.makedirs(cert_dir, exist_ok=True)
    cert = os.path.join(cert_dir, "cert.pem")
    key = os.path.join(cert_dir, "key.pem")
    if not (os.path.exists(cert) and os.path.exists(key)):
        subprocess.run(
            [
                "openssl",
                "req",
                "-x509",
                "-newkey",
                "rsa:2048",
                "-nodes",
                "-keyout",
                key,
                "-out",
                cert,
                "-days",
                "365",
                "-subj",
                f"/CN={ip}",
            ],
            check=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
    srv = http.server.ThreadingHTTPServer(("0.0.0.0", HTTPS_PORT), Proxy)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(cert, key)
    srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
    print("Veloverse Phone Bridge (HTTPS) ready!")
    print(f"  Open on your phone: https://{ip}:{HTTPS_PORT}")
    print("  (Accept the self-signed certificate warning once, then tap Pair by Smart trainer)")
    srv.serve_forever()


if __name__ == "__main__":
    main()
