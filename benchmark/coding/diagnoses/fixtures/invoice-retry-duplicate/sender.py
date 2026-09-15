def create_invoice(client, order, job):
    key = f"invoice:{order['id']}:{job.attempt}"
    return client.post("/drafts", json={"order_id": order["id"]},
                       headers={"Idempotency-Key": key})
