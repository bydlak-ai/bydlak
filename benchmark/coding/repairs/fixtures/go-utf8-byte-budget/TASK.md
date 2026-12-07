# go-utf8-byte-budget

Fix `PrefixWithinBytes` in `prefix.go`. Given valid UTF-8 and a byte budget, return the longest prefix that fits and ends on a Unicode code point boundary. Nonpositive budgets yield an empty string. Count bytes, not runes or grapheme clusters, and preserve the original bytes without normalization.
