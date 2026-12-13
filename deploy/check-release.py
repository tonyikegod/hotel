"""Run on a release testing machine (Python 3.9+), outside production."""
import hashlib
import pathlib
import platform
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request


def check(folder):
    system = platform.system()
    cpu = platform.machine().lower()
    if system == "Windows" and cpu == "amd64":
        name = "hms.exe"
    elif system == "Linux" and cpu in ("amd64", "x86_64", "arm64", "aarch64"):
        name = "hms-linux-" + ("arm64" if cpu in ("arm64", "aarch64") else "amd64")
    else:
        sys.exit("Use Windows x64, Linux x64 or Linux ARM64")
    binary = folder / name
    hashes = {n: h for h, n in (line.split() for line in (folder / "SHA256SUMS").read_text().splitlines())}
    for target in ("hms-linux-amd64", "hms-linux-arm64", "hms.exe"):
        if target not in hashes:
            sys.exit(f"Missing checksum for {target}")
    if hashlib.sha256(binary.read_bytes()).hexdigest() != hashes[name]:
        sys.exit("Incorrect checksum")
    with tempfile.TemporaryDirectory() as tmp:
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            addr = "127.0.0.1:" + str(sock.getsockname()[1])
        # Hide the temporary first-login password even in CI logs.
        with subprocess.Popen([str(binary), "edge", "-listen", addr, "-data", tmp,
                               "-backup-dir", "off"], stdout=subprocess.DEVNULL) as p:
            try:
                opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
                for _ in range(60):
                    if p.poll() is not None:
                        sys.exit(f"Server stopped with exit code {p.returncode}")
                    try:
                        with opener.open("http://" + addr + "/", timeout=1) as response:
                            if response.status == 200 and b"app.js" in response.read():
                                print(name, "checksum OK, staff app opened")
                                return
                    except OSError:
                        pass
                    time.sleep(.25)
                sys.exit("Staff app did not open")
            finally:
                p.terminate()
                try:
                    p.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    p.kill()


if __name__ == "__main__":
    check(pathlib.Path(sys.argv[1]).resolve())
