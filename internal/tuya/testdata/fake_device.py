"""A fake Tuya plug for interoperability tests, built on tinytuya's own
framing and crypto (message_helper, AESCipher). Speaks 3.5, 3.4 and 3.3.

    python3 fake_device.py PORT DEVICE_ID LOCAL_KEY VERSION
"""
import hmac, json, os, socket, struct, sys, threading
from hashlib import sha256
from tinytuya.core import header as H
from tinytuya.core.crypto_helper import AESCipher
from tinytuya.core.message_helper import TuyaMessage, pack_message, unpack_message, parse_header

port, dev_id, real_key, version = int(sys.argv[1]), sys.argv[2], sys.argv[3].encode(), sys.argv[4]
state = {"1": False, "19": 0}
lock = threading.Lock()


def frame_reader(sock):
    """Frames can arrive back to back in one read; keep the leftovers."""
    buf = b""

    def read():
        nonlocal buf
        while True:
            try:
                h = parse_header(buf)
                if len(buf) >= h.total_length:
                    frame, buf = buf[:h.total_length], buf[h.total_length:]
                    return frame
            except Exception:
                pass
            chunk = sock.recv(4096)
            if not chunk:
                return None
            buf += chunk
    return read


def serve(sock):
    key, seq = real_key, 1000
    local_nonce = remote_nonce = None
    vh = version.encode() + H.PROTOCOL_3x_HEADER
    read_frame = frame_reader(sock)

    def send(cmd, payload, k):
        nonlocal seq
        seq += 1
        if version == "3.5":
            msg = TuyaMessage(seq, cmd, 0, payload, 0, True, H.PREFIX_6699_VALUE, True)
            sock.sendall(pack_message(msg, hmac_key=k))
        else:
            if version == "3.4" and payload:
                payload = AESCipher(k).encrypt(payload, use_base64=False)
            # 55AA replies carry a 4-byte return code before the payload
            msg = TuyaMessage(seq, cmd, 0, struct.pack(">I", 0) + payload, 0, True, H.PREFIX_55AA_VALUE, False)
            sock.sendall(pack_message(msg, hmac_key=k if version == "3.4" else None))

    while True:
        data = read_frame()
        if data is None:
            return
        if version != "3.3":
            m = unpack_message(data, hmac_key=key, no_retcode=True)
            if not m.crc_good:
                print("bad GCM tag", file=sys.stderr); return
        else:
            m = unpack_message(data, no_retcode=True)
            if not m.crc_good:
                print("bad CRC", file=sys.stderr); return
        p = m.payload
        if version == "3.4":
            p = AESCipher(key).decrypt(p, use_base64=False, decode_text=False)
        if m.cmd == 3:  # session start
            local_nonce, remote_nonce = p[:16], os.urandom(16)
            send(4, remote_nonce + hmac.new(real_key, local_nonce, sha256).digest(), real_key)
        elif m.cmd == 5:  # session finish
            if p[:32] != hmac.new(real_key, remote_nonce, sha256).digest():
                print("bad finish hmac", file=sys.stderr); return
            x = bytes(a ^ b for a, b in zip(local_nonce, remote_nonce))
            if version == "3.4":
                key = AESCipher(real_key).encrypt(x, use_base64=False, pad=False)
                continue
            key = AESCipher(real_key).encrypt(x, use_base64=False, pad=False, iv=local_nonce[:12])[12:28]
        elif m.cmd in (13, 7):  # control
            if p.startswith(version.encode()):
                p = p[len(vh):]
            if version == "3.3":
                p = AESCipher(real_key).decrypt(p, use_base64=False, decode_text=False)
            req = json.loads(p)
            dps = req["data"]["dps"] if "data" in req else req["dps"]
            with lock:
                state.update(dps)
                snapshot = dict(state)
            send(m.cmd, b"", key)  # ack
            body = json.dumps({"dps": snapshot, "t": 1}).replace(" ", "").encode()
            if version == "3.3":
                body = AESCipher(real_key).encrypt(body, use_base64=False)
            send(8, vh + body, key)  # status report
        elif m.cmd in (16, 10):  # status query
            with lock:
                body = json.dumps({"dps": dict(state)}).replace(" ", "").encode()
            if version == "3.3":
                body = AESCipher(real_key).encrypt(body, use_base64=False)
            send(m.cmd, body, key)
        elif m.cmd == 9:
            send(9, b"", key)


srv = socket.socket()
srv.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
srv.bind(("127.0.0.1", port))
srv.listen()
print("ready", flush=True)
while True:
    c, _ = srv.accept()
    threading.Thread(target=lambda c=c: (serve(c), c.close()), daemon=True).start()
