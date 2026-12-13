"""Make deterministic LAN test fixtures with tinytuya. No devices needed."""
import json
import sys
from tinytuya.core.udp_helper import udpkey, encrypt, decrypt_udp
from tinytuya.core.message_helper import TuyaMessage, pack_message

frames = {}
for index, version in enumerate(("3.1", "3.3", "3.4", "3.5")):
    data = dict(gwId="fixture", name="Room 102 lights", ip="192.168.2.7", version=version)
    payload = json.dumps(data, separators=(",", ":")).encode()
    if index < 2:
        body = payload if not index else encrypt(payload, udpkey)
        frame = pack_message(TuyaMessage(1, 1 if not index else 19, 0, bytes(4) + body, 0))
    else:
        nonce = bytes([index]) * 12
        frame = pack_message(TuyaMessage(1, 19, None, payload, 0, True, 0x6699, nonce), hmac_key=udpkey)
    assert json.loads(decrypt_udp(frame)) == data
    frames[version] = frame.hex()

json.dump(frames, sys.stdout, indent=2)
print()
