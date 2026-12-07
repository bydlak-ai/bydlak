# Restrict vouchers to sale items

Change `cart.ts` and `voucher.ts` without changing their exported signatures.
`totalCents` includes all lines at unit price times quantity, but `SAVE10`
discounts only the `sale` subtotal, not `gift` lines. Trim surrounding
whitespace and ignore case in voucher codes. Round the 10% discount down once
on the eligible subtotal. Unknown codes leave the total unchanged. Prices
and quantities are non-negative integers.
