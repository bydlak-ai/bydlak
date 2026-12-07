# go-read-final-chunk

Fix `Capture` in `capture.go`. Return all bytes read from the reader, in order, even when a read returns bytes and an error together. Direct `io.EOF` ends the stream successfully. For any other read error, return that error and all bytes collected through the failing read. Keep the signature.
