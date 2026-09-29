# Parse byte sizes without rounding through float64

In this slice of `dustin/go-humanize`, fix `ParseBytes` in `bytes.go`. Large decimal inputs can round to a different integer before conversion, and the maximum `uint64` can be rejected despite being representable.

Interpret the number and unit exactly. Multiply by the unit multiplier, then truncate toward zero to whole bytes. Accept the result if the truncated integer fits in `uint64`, including `18446744073709551615`; return an error on overflow. Preserve the existing nonnegative decimal input format, comma stripping, case-insensitive SI/IEC units and aliases, and whitespace handling between and after number and unit. Do not add support for signs or scientific notation. Malformed numbers and unknown units must still fail. Leave `Bytes` and `IBytes` behavior unchanged.

Only edit `bytes.go`. Use the Go standard library; do not add dependencies. The included upstream tests can be run with `go test ./...`.
