"""Quickstart: reserve stock, charge the card, email the customer."""

from harbor import Inventory, charge_card, reserve_stock, send_email

inventory = Inventory(on_hand={"mug-blue": 10})
reserve_stock(inventory, "mug-blue", 2)
charge_id = charge_card("order-42", "tok_visa", 2400)
send_email("ada@example.com", "Thanks for your order", f"Charge {charge_id} succeeded.")
