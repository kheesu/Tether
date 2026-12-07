# Built-in helper library loaded via:
#   load("@tether//discussion.star", "all_pass", "converged", "majority", "count", "can_stop")

def all_pass(entries):
    """Return True when entries is non-empty and every entry has STATUS == 'PASS'."""
    if not entries:
        return False
    for e in entries:
        if e.fields.get("STATUS") != "PASS":
            return False
    return True

def converged(entries, key = "STANCE"):
    """Return True when at least two entries agree on normalized key with none BLOCKED."""
    if len(entries) < 2:
        return False
    first = ""
    for e in entries:
        if e.fields.get("STATUS") == "BLOCKED":
            return False
        raw = e.fields.get(key)
        if raw == None:
            return False
        norm = normalize_stance(str(raw))
        if not norm:
            return False
        if not first:
            first = norm
        elif norm != first:
            return False
    return first != ""

def majority(entries, key):
    """Return the value that appears strictly more than half the time, or None."""
    if not entries:
        return None
    counts = {}
    for e in entries:
        v = e.fields.get(key)
        if v == None:
            continue
        counts[v] = counts.get(v, 0) + 1
    threshold = len(entries) / 2
    for v, n in counts.items():
        if n > threshold:
            return v
    return None

def count(entries, key, value):
    """Return how many entries have fields[key] == value."""
    total = 0
    for e in entries:
        if e.fields.get(key) == value:
            total += 1
    return total

def can_stop(room):
    """Return True when no pending user steers are waiting to be discussed."""
    return len(room.steers) == 0
