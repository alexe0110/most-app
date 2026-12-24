// Package fileop is the file operations the bots share, over the platform/convert
// engine: photos to PDF, image compression and conversion, PDF pages, reading
// metadata and cleaning it with a check of the copy. It adds what every caller
// would repeat: the limits, a timeout per operation, and the facts about the
// result (Result). Bytes in, result out.
//
// Not here: downloads and the media slot (platform/tg, platform/admission), and
// what each bot owns: file names, texts, sessions, saving. There is no limiter of
// its own either: convert runs under the caller's slot or its own cap. Errors of
// convert pass through, so callers match them with errors.Is. The text of an
// Inspect or Clean error can quote bytes of the user's file: log its class, never
// the text.
package fileop
