#!/usr/bin/env python3
"""Split selftest: stable hashes, sensitivity to dataset changes, held-out repos."""

import copy
from pathlib import Path
import sys
import unittest

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parent))
import split  # noqa: E402


def task(i, repo="r1"):
    return {"id": f"ds/{repo}/{i}", "dataset": "ds", "repo": repo, "corpus": f"c-{repo}", "query": f"query {i}",
            "relevant": [{"path": f"f{i}.py"}], "secondary": [], "slices": []}


DATA = {"ds": [task(i) for i in range(200)] + [task(i, "r2") for i in range(20)],
        "other": [dict(task(i, "r3"), dataset="other", id=f"other/{i}") for i in range(30)]}


class SplitSelfTest(unittest.TestCase):
    def test_same_inputs_same_hash(self):
        a = split.make(DATA, "t")
        b = split.make(copy.deepcopy({k: list(reversed(v)) for k, v in DATA.items()}), "t")
        self.assertEqual(a, b)
        self.assertEqual(split.verify(a, DATA), [])

    def test_changing_a_dataset_changes_the_hash(self):
        a = split.make(DATA, "t")
        changed = copy.deepcopy(DATA)
        changed["other"][0]["query"] = "a different query"
        b = split.make(changed, "t")
        self.assertNotEqual(a["sha256"], b["sha256"])
        self.assertEqual(a["dev"], b["dev"])
        self.assertEqual(split.verify(a, changed), ["dataset other changed since the split was made"])
        tampered = dict(a, dev=a["dev"][1:])
        self.assertIn("split content does not match its sha256 (edited after it was made)",
                      split.verify(tampered, DATA))

    def test_shares_and_heldout_repos(self):
        s = split.make(DATA, "t", heldout_repos=["r2"])
        self.assertEqual(len(s["dev"]) + len(s["heldout"]), 250)
        self.assertTrue(all("/r2/" not in i for i in s["dev"]))
        r1_dev = sum(1 for i in s["dev"] if "/r1/" in i)
        self.assertTrue(120 <= r1_dev <= 160, r1_dev)
        # Adding tasks never moves existing ones.
        more = copy.deepcopy(DATA)
        more["ds"].append(task(999))
        t = split.make(more, "t", heldout_repos=["r2"])
        self.assertTrue(set(s["dev"]) <= set(t["dev"]))
        print(f"dev {len(s['dev'])}, held out {len(s['heldout'])}, sha256 {s['sha256'][:16]}", flush=True)


if __name__ == "__main__":
    unittest.main()
