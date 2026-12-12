"""Customer notifications by email."""

import smtplib
from email.message import EmailMessage
from string import Template

TEMPLATES = {
    "shipped": Template("Hi $name,\n\nyour order $order_id has shipped and will arrive on $eta.\n"),
    "cancelled": Template("Hi $name,\n\nyour order $order_id was cancelled. You have not been charged.\n"),
}


def render(template: str, **fields: str) -> str:
    """Fill in a named message template."""
    return TEMPLATES[template].substitute(**fields)


def send_email(to: str, subject: str, body: str, host: str = "localhost", port: int = 25) -> None:
    """Send a plain-text email to a customer through the SMTP relay."""
    msg = EmailMessage()
    msg["From"] = "orders@harbor.example"
    msg["To"] = to
    msg["Subject"] = subject
    msg.set_content(body)
    with smtplib.SMTP(host, port) as smtp:
        smtp.send_message(msg)


def notify_shipped(customer: dict, order_id: str, eta: str) -> None:
    """Tell the customer their order is on its way."""
    body = render("shipped", name=customer["name"], order_id=order_id, eta=eta)
    send_email(customer["email"], f"Order {order_id} shipped", body)
