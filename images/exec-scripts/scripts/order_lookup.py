"""order_lookup: the one python script exec-scripts runs.

Reads {"order_id": ..., "user_id": ...} on stdin and prints one JSON line with sorted keys
and no spaces. An order that is missing or belongs to another user prints {"found":false}.
The script filters by the caller's user itself, so its output never carries another user's
order. A missing key exits 2. Runs with python3 -I, reads only its baked-in data.
"""

import json
import sys

ORDERS_FILE = "/opt/durin/data/orders.json"
FIELDS = ("amount_cents", "currency", "order_id", "payment_method_id", "user_id")


def main():
    try:
        request = json.load(sys.stdin)
    except ValueError:
        sys.stderr.write("stdin is not JSON\n")
        return 2
    if not isinstance(request, dict):
        sys.stderr.write("stdin is not a JSON object\n")
        return 2
    for key in ("order_id", "user_id"):
        if not isinstance(request.get(key), str):
            sys.stderr.write("missing key %s\n" % key)
            return 2
    with open(ORDERS_FILE, encoding="utf-8") as handle:
        orders = json.load(handle)
    answer = {"found": False}
    for order in orders:
        if order["order_id"] == request["order_id"] and order["user_id"] == request["user_id"]:
            answer = {field: order[field] for field in FIELDS}
            answer["found"] = True
            break
    sys.stdout.write(json.dumps(answer, sort_keys=True, separators=(",", ":")) + "\n")
    return 0


if __name__ == "__main__":
    sys.exit(main())
