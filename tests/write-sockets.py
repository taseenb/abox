#!/usr/bin/env python3
# write-sockets.py ROOT: writes the listening sockets that ss-style LISTEN lines on stdin name (the local address,
# fourth field) as the kernel's tables under ROOT/proc/net/tcp and tcp6 (no line: empty tables).
import ipaddress
import os
import struct
import sys

HEAD = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
root = sys.argv[1]
tables = {"tcp": [HEAD], "tcp6": [HEAD]}
for line in sys.stdin:
    f = line.split()
    if len(f) < 4 or f[0] != "LISTEN":
        continue
    host, _, port = f[3].rpartition(":")
    if host == "*":
        host = "::"
    addr = ipaddress.ip_address(host.strip("[]"))
    raw = addr.packed
    words = "".join("%08X" % struct.unpack("=I", raw[i:i + 4])[0] for i in range(0, len(raw), 4))
    table = "tcp6" if addr.version == 6 else "tcp"
    tables[table].append("   0: %s:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0 100 0 0 10 0\n"
                         % (words, int(port)))
os.makedirs(os.path.join(root, "proc", "net"), exist_ok=True)
for name, lines in tables.items():
    with open(os.path.join(root, "proc", "net", name), "w") as out:
        out.writelines(lines)
