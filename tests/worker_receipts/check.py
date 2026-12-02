"""Run against the marketplace scripts extracted at 5c357924 into a temporary directory.

Copy worker_calls.py beside the extracted fixtures/direct_reply_runner.py before running.
Arguments: extracted scripts directory, server agent, old seed agent, Go projection test binary.
"""
from pathlib import Path
import sys
import unittest

scripts, agent, old, handler = (Path(value).resolve(strict=True) for value in sys.argv[1:])
sys.path.insert(0, str(scripts))
from check_ledger_transitions import START, WriterContract


class ProviderFlow(WriterContract):
    def setUp(self):
        super().setUp()
        self.call.manager["provider_handler"] = str(handler)

    def patch(self, task, turn, key, **patch):
        if "session_seq" in patch:
            state = self.state(task)
            self.must_refuse("turn_patch", dict(task_id=task, turn_id=turn, expected_version=state["task"]["version"],
                expected_turn_version=state["turn_version"], request_id="other-sequence",
                turn=dict(session_seq=patch["session_seq"] + 1)))
        return super().patch(task, turn, key, **patch)

    def dispatch(self, task, final=None):
        base, done = super().dispatch(task, final)
        for key, changes in (("wrong-final", dict(response=final+"?")), ("wrong-end", dict(ended_at="2000-01-01T00:00:00Z"))):
            self.must_refuse("turn_patch", dict(base, request_id=key, expected_turn_version=self.state(task)["turn_version"],
                turn=dict(dict(response=final, ended_at=done["ended_at"]), **changes)))
        other = "other-assignment"
        self.create(other, session_id="another-worker")
        other_turn = self.submit(other, "another-input", "Inspect the report")
        claim = self.patch(other, other_turn, "other-claim", started_at=START, instruction="Inspect the report")
        for phase in ("intended", "dispatched"):
            self.call("turn_dispatch", dict(task_id=other, turn_id=other_turn, expected_version=1,
                expected_turn_version=self.state(other)["turn_version"], claim_token=claim["claim_token"],
                operation_key="inspect", operation_target="another-worker", dispatch_state=phase, request_id=other+phase))
        self.must_refuse("turn_patch", dict(task_id=other, turn_id=other_turn, expected_version=1,
            expected_turn_version=self.state(other)["turn_version"], request_id="foreign-intake",
            turn=dict(session_seq=done["seq"])))
        return base, done


suite = unittest.TestSuite()
for role in ("single", "monitor"):
    test = ProviderFlow("test_accepted_worker_result")
    test.agent, test.old, test.role = str(agent), str(old), role
    suite.addTest(test)
raise SystemExit(not unittest.TextTestRunner(verbosity=2).run(suite).wasSuccessful())
