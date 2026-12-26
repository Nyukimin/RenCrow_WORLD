import unittest
from story_reference import project


class Projection(unittest.TestCase):
    scope = ("世界", "T", "E")
    data = dict(world_id="世界", timeline_id="T", timeline_epoch="E",
                state_seq=7, state_hash="d"*64, state={"actors": ["private"]})

    def test_minimum(self):
        ref = project(self.data, self.scope)
        self.assertEqual(set(ref), {"world_id", "timeline_id", "timeline_epoch", "format",
                                    "state_seq", "state_hash", "from_event_seq", "to_event_seq"})
        self.assertEqual((ref["from_event_seq"], ref["to_event_seq"]), (7, 7))

    def test_bad_input(self):
        for change in [dict(timeline_epoch="X"), dict(state_seq=True), dict(state_seq=-1),
                       dict(state_hash="bad"), dict(state=None), dict(world_id="世界 ")]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                project(self.data | change, self.scope)


if __name__ == "__main__":
    unittest.main()
