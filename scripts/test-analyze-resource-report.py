"""用最小采样记录验证 Windows 资源报告的口径。"""

import runpy
import unittest
from copy import deepcopy
from pathlib import Path


summarize = runpy.run_path(str(Path(__file__).with_name("analyze-resource-report.py")))["summarize"]


def fixture():
    def sample(n, phase, events):
        host = {
            "pid": 9, "createdAt": "start", "handles": events + 1, "threads": 2,
            "handleTypes": {"Event": events, "File": 1}, "tcpConnections": 1,
            "workingSetBytes": 100, "privateBytes": 90,
        }
        return {"phase": phase, "elapsedSeconds": n, "processes": [{"pid": 20}, host]}

    return {
        "rootPid": 9, "outcomes": [{}] * 4, "cycles": 4, "idleSeconds": 90,
        "samples": [
            sample(0, "baseline", 9), sample(1, "baseline", 10),
            sample(2, "load-1", 5000), sample(3, "settled-1", 250),
            sample(4, "settled-1", 12), sample(5, "settled-2", 14),
            sample(6, "settled-3", 14), sample(7, "settled-4", 16),
            sample(8, "idle-90s", 15), sample(9, "idle-90s", 14),
        ],
    }


class ReportTest(unittest.TestCase):
    def test_process_and_phase_boundaries(self):
        summary = summarize(fixture())
        self.assertEqual(summary["metrics"]["handles"], {
            "baseline": 11, "earlyMedian": 14, "lateMedian": 16, "settledDelta": 2,
            "idleMin": 15, "idleMax": 16, "final": 15, "net": 4,
        })
        self.assertEqual(summary["handleTypes"]["Event"]["net"], 4)
        self.assertEqual(summary["handleTypes"]["File"]["net"], 0)
        self.assertIsNone(summary["threadControl"])

    def test_thread_control_keeps_unexplained_handles(self):
        report = fixture()
        for sample in report["samples"]:
            host = sample["processes"][1]
            counts = {"Event": 10, "Thread": 5, "IRTimer": 10, "WaitCompletionPacket": 5, "File": 1}
            if sample["phase"] != "baseline":
                # 两个额外线程，一对 TCP 句柄，另有一个文件句柄。
                counts.update(Event=15, Thread=8, IRTimer=14, WaitCompletionPacket=7, File=2)
            if sample["phase"] == "settled-3":
                counts["Event"] += 1
            host.update(handleTypes=counts, handles=sum(counts.values()))
        control = summarize(report)["threadControl"]
        self.assertEqual(control["alignedCycles"], 3)
        self.assertEqual(control["settled"][2]["eventResidual"], 1)
        self.assertEqual(control["settled"][2]["otherDelta"], 2)
        self.assertEqual(control["final"], {
            "packetDelta": 2, "additionalPairs": 1, "timerResidual": 0, "eventResidual": 0,
            "fileDelta": 1, "otherDelta": 1,
        })

    def test_new_and_disappearing_types(self):
        report = fixture()
        report["samples"][-1]["processes"][1]["handleTypes"] = {"Event": 14, "Timer": 1}
        types = summarize(report)["handleTypes"]
        self.assertEqual(types["File"]["net"], -1)
        self.assertEqual(types["Timer"]["net"], 1)

    def test_disconnect_does_not_replace_idle(self):
        report = fixture()
        drained = deepcopy(report["samples"][-1])
        drained.update(phase="drained", elapsedSeconds=10)
        drained["processes"][1].update(handles=14, handleTypes={"Event": 14}, tcpConnections=1, tcpListeners=1)
        report["samples"].append(drained)
        summary = summarize(report)
        self.assertEqual(summary["metrics"]["handles"]["final"], 15)
        self.assertEqual(summary["afterDisconnect"], {
            "handles": 14, "tcpConnections": 1, "tcpListeners": 1, "fileHandles": 0,
        })

    def test_reject_partial_reports(self):
        for field, value in (("handles", 0), ("pid", 10), ("createdAt", "another")):
            report = fixture()
            report["samples"][-1]["processes"][1][field] = value
            with self.assertRaises(ValueError):
                summarize(report)
        report = fixture()
        report["samples"].pop(5)
        with self.assertRaises(ValueError):
            summarize(report)
        report = fixture()
        report["measurementErrors"] = ["incomplete"]
        with self.assertRaises(ValueError):
            summarize(report)


if __name__ == "__main__":
    unittest.main()
