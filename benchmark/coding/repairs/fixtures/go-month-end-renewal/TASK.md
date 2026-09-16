# go-month-end-renewal

Fix `NextRenewal` in `renewal.go`. Move a timestamp to the following calendar month in its existing location, keeping its day of month if possible and otherwise clamping to the last day of the target month. Preserve the local hour, minute, second, and nanosecond for representable local times, along with the location. Keep the function signature.
