"""Small, unique files generated without reading local documents."""

from hashlib import sha256
from io import BytesIO
from struct import pack
import zlib


def named_bytes(name: str, data: bytes) -> BytesIO:
    stream = BytesIO(data)
    stream.name = name
    return stream


def large_pdf(name: str) -> BytesIO:
    """A PDF over the 20 MB that a bot may download: too large for the cloud, fine for Telegram."""
    return pdf(name, padding=21 * 1024 * 1024)


def pdf(name: str, padding: int = 0) -> BytesIO:
    """One page with the name on it; padding bytes go into an object that no page uses."""
    content = f"BT /F1 14 Tf 20 100 Td ({name}) Tj ET".encode("ascii")
    objects = [
        b"<< /Type /Catalog /Pages 2 0 R >>",
        b"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
        b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 150] "
        b"/Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
        f"<< /Length {len(content)} >>\nstream\n".encode() + content + b"\nendstream",
    ]
    if padding:
        objects.append(f"<< /Length {padding} >>\nstream\n".encode() + bytes(padding) + b"\nendstream")
    data = bytearray(b"%PDF-1.4\n")
    offsets = [0]
    for i, obj in enumerate(objects, 1):
        offsets.append(len(data))
        data.extend(f"{i} 0 obj\n".encode() + obj + b"\nendobj\n")
    xref = len(data)
    data.extend(f"xref\n0 {len(offsets)}\n0000000000 65535 f \n".encode())
    for offset in offsets[1:]:
        data.extend(f"{offset:010d} 00000 n \n".encode())
    data.extend(f"trailer\n<< /Size {len(offsets)} /Root 1 0 R >>\nstartxref\n{xref}\n%%EOF\n".encode())
    return named_bytes(name + ".pdf", bytes(data))


def png(name: str) -> BytesIO:
    """A small picture whose colours depend on the name."""
    def chunk(kind: bytes, payload: bytes) -> bytes:
        return pack(">I", len(payload)) + kind + payload + pack(">I", zlib.crc32(kind + payload))

    size = 64
    colors = sha256(name.encode("ascii")).digest()
    pixels = b"".join(
        b"\x00" + bytes(colors[(x + y * 3) % len(colors)] for x in range(size * 3))
        for y in range(size)
    )
    data = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0))
    data += chunk(b"IDAT", zlib.compress(pixels)) + chunk(b"IEND", b"")
    return named_bytes(name + ".png", data)
