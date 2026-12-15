"""Inspect packet headers from the private WSL fixture, discarding payloads."""
import collections
import statistics
import struct
import sys
from pathlib import Path

def frames(data):
    assert data[:4] == b'\xd4\xc3\xb2\xa1'
    assert struct.unpack_from('<I', data, 20)[0] == 1
    index = 24
    while index < len(data):
        sec, us, saved, _ = struct.unpack_from('<IIII', data, index)
        packet = data[index+16:index+16+saved]
        assert len(packet) == saved and packet[12:14] == b'\x08\x00'
        index += 16 + saved
        tcp = 14 + (packet[14] & 15)*4
        length = struct.unpack_from('>H', packet, 16)[0] - (tcp-14) - (packet[tcp+12] >> 4)*4
        src, _, seq, ack = struct.unpack_from('>HHII', packet, tcp)
        yield sec*10**6 + us, src, length, seq, ack, packet[tcp+13]

def analyze(filename, port):
    capture = list(frames(Path(filename).read_bytes()))
    assert capture[0][5] & 2, 'Missing SYN'
    end = [(t, s, flags) for t, s, _, _, _, flags in capture if flags & 5]
    assert end, 'Incomplete capture. No FIN or RST.'
    first = end[0][0]
    print('Flow end (us from the first FIN or RST):', [
        (t-first, 'Ubuntu' if s == port else 'client', 'RST' if f & 4 else 'FIN')
        for t, s, f in end[:4]])
    out = [(t, length, ack) for t, s, length, seq, ack, flags in capture if s != port and flags & 16 and t <= first]
    data = [(t, n, a) for t, n, a in out if n > 0]
    print('Client TCP payload bytes and counts:', collections.Counter(n for _, n, _ in data).most_common(6))
    print('Last payloads (us from end, bytes):', [(t-first, n) for t, n, _ in data[-18:]])
    acks = [a for t, _, a in out if t < first - 3600]
    if acks:
        diff = (out[-1][-1] - acks[-1]) % 2**32
        print('Final 3.6 ms, number of data segments and ACK advance:', sum(t >= first - 3600 for t, _, _ in data), diff)
    reads = [t for t, n, _ in data if n == 68]
    if len(reads) >= 2:
        print('Median spacing of 68-byte sends in microseconds:', statistics.median(y - x for x, y in zip(reads, reads[1:])))

if __name__ == '__main__':
    analyze(sys.argv[1], int(sys.argv[2]))
