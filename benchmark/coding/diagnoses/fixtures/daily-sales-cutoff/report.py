from datetime import UTC, datetime, time, timedelta

def bounds(report_day, store_timezone):
    start = datetime.combine(report_day, time.min, tzinfo=UTC)
    return start, start + timedelta(days=1)

SALES_SQL = "SELECT id FROM orders WHERE placed_at >= %s AND placed_at < %s"
