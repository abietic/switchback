import json
from unittest import TestCase
from unittest.mock import Mock, patch

from candidate_pair import Pair


class HandoffTest(TestCase):
    def setUp(self):
        self.pair = Pair.__new__(Pair)
        self.pair.release = {"engine": "engine"}
        self.pair.network = "dedicated"
        self.pair.web = "web"
        self.pair.state = {"database": "original",
                           "old": {"container": "old", "image": "oi", "commit": "old-commit"},
                           "candidate": {"container": "new", "image": "ni", "commit": "new-commit"}}
        self.pair.database_identity = Mock(return_value="original")
        self.pair.capacity = Mock(return_value={"capacity": 0, "continuity": 0})
        self.pair.assert_deployment = Mock()
        self.pair.request = Mock(return_value=json.dumps({"workspace_revision_id": "git-new-commit"}))
        self.containers = {"old": {"Image": "oi", "State": {"Running": True}},
                           "new": {"Image": "ni", "State": {"Running": False}},
                           "web": {"NetworkSettings": {"Networks": {"dedicated": {"IPAddress": "127.0.0.1"}}}}}
        self.actions = []

    def docker(self, action, *args):
        if action == "info":
            return "engine"
        self.actions.append((action, args[-1]))
        if action in ("start", "stop"):
            self.containers[args[-1]]["State"]["Running"] = action == "start"

    def invoke(self, method, *args):
        with patch("candidate_pair.docker", side_effect=self.docker), patch("candidate_pair.inspect",
                side_effect=self.containers.__getitem__):
            return getattr(self.pair, method)(*args)

    def test_repeated_promotion_then_restoration_preserves_container_identity(self):
        self.invoke("promote")
        actions = [("stop", "old"), ("start", "new"), ("restart", "web")]
        self.assertEqual(self.actions, actions)
        self.invoke("promote")
        self.assertEqual(self.actions, actions)
        self.invoke("activate", "old")
        self.assertEqual(self.actions[3:], [("stop", "new"), ("start", "old"), ("restart", "web")])

    def test_target_image_drift_and_active_reservations_block_switch(self):
        self.containers["new"]["Image"] = "other"
        with self.assertRaisesRegex(RuntimeError, "image mismatch"):
            self.invoke("activate", "candidate")
        self.containers["new"]["Image"] = "ni"
        self.pair.capacity.return_value["capacity"] = 1
        with self.assertRaisesRegex(RuntimeError, "reservations"):
            self.invoke("activate", "candidate")
        self.assertEqual(self.actions, [])

    def test_failed_candidate_readiness_restores_previous_backend(self):
        self.pair.assert_deployment.side_effect = [RuntimeError("not ready"), None]
        with self.assertRaisesRegex(RuntimeError, "not ready"):
            self.invoke("promote")
        self.assertTrue(self.containers["old"]["State"]["Running"])
        self.assertFalse(self.containers["new"]["State"]["Running"])
