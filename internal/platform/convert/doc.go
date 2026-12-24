// Package convert makes a PDF from images, shrinks images under a size limit,
// makes stickers (with an outline and a text) and mosaic tiles, merges, trims and
// rotates PDFs, and reads and strips file metadata (Inspect, Strip). Pure: bytes
// in, bytes out, no I/O. Every decode-heavy operation runs under one shared
// concurrency cap and the caller's context, so set a deadline on it.
package convert
