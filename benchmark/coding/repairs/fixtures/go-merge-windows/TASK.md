# go-merge-windows

Fix `MergeWindows` in `windows.go`. It takes half-open intervals `[Start, End)` in any order and returns their merged coverage sorted by `Start`. Omit empty or reversed intervals. Merge overlapping intervals, but keep intervals that only touch separate. Do not modify the input slice or return a slice backed by it. Keep the public API.
