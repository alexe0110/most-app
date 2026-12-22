"""The generated files must be valid, unique and, for the large one, over the limit of the cloud."""

from collections.abc import Callable
from io import BytesIO
import re
import zlib

import pytest

from synthetic import large_pdf, pdf, png


@pytest.mark.parametrize("make", [pdf, large_pdf])
def test_pdf_offsets_point_to_its_objects(make: Callable[[str], BytesIO]) -> None:
    file = make("e2e-f2-1a2b3c4d")
    data = file.getvalue()
    assert file.name == "e2e-f2-1a2b3c4d.pdf" and data.startswith(b"%PDF-") and data.endswith(b"%%EOF\n")
    table = int(re.search(rb"startxref\n(\d+)\n", data[-64:])[1])
    assert data[table:].startswith(b"xref\n")
    offsets = [int(offset) for offset in re.findall(rb"(\d{10}) 00000 n ", data[table:])]
    assert len(offsets) >= 5
    for number, offset in enumerate(offsets, 1):
        assert data[offset:].startswith(b"%d 0 obj\n" % number)


def test_large_pdf_is_over_the_limit_of_the_cloud() -> None:
    size = len(large_pdf("a").getvalue())
    assert 20 * 1024 * 1024 < size < 25 * 1024 * 1024


def test_png_chunks_are_intact() -> None:
    file = png("e2e-f1-1a2b3c4d")
    data, position, kinds = file.getvalue(), 8, []
    while position < len(data):
        length = int.from_bytes(data[position:position + 4])
        body = data[position + 4:position + 8 + length]
        assert zlib.crc32(body) == int.from_bytes(data[position + 8 + length:position + 12 + length])
        kinds.append(body[:4])
        position += 12 + length
    assert file.name == "e2e-f1-1a2b3c4d.png" and kinds == [b"IHDR", b"IDAT", b"IEND"]


@pytest.mark.parametrize("make", [pdf, large_pdf, png])
def test_files_of_different_names_differ(make: Callable[[str], BytesIO]) -> None:
    assert make("e2e-f1-1a2b3c4d").getvalue() != make("e2e-f1-1a2b3c4e").getvalue()
