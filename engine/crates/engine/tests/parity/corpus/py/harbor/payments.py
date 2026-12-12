"""Card payments through the payment gateway, with idempotency keys."""

import hashlib
import json
import urllib.request


class PaymentError(Exception):
    """The gateway declined or failed a payment."""


GATEWAY_URL = "https://payments.example.com/v1"


def _idempotency_key(order_id: str, amount_cents: int) -> str:
    """The same order and amount always map to the same key, so retries never double charge."""
    return hashlib.sha256(f"{order_id}:{amount_cents}".encode()).hexdigest()


def _post(path: str, body: dict, key: str) -> dict:
    req = urllib.request.Request(
        GATEWAY_URL + path,
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json", "Idempotency-Key": key},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=10) as resp:
        return json.load(resp)


def charge_card(order_id: str, card_token: str, amount_cents: int, currency: str = "EUR") -> str:
    """Charge a tokenized card and return the gateway's charge id."""
    if amount_cents <= 0:
        raise PaymentError("amount must be positive")
    result = _post(
        "/charges",
        {"source": card_token, "amount": amount_cents, "currency": currency},
        _idempotency_key(order_id, amount_cents),
    )
    if result.get("status") != "succeeded":
        raise PaymentError(result.get("failure_message", "declined"))
    return result["id"]


def refund(charge_id: str, amount_cents: int | None = None) -> str:
    """Refund a charge in full, or partially when an amount is given."""
    body = {"charge": charge_id}
    if amount_cents is not None:
        body["amount"] = amount_cents
    result = _post("/refunds", body, f"refund:{charge_id}:{amount_cents}")
    return result["id"]
