"""按负载轮次和 Windows 对象类型核对独立服务进程的资源报告。"""

import argparse
import json
from pathlib import Path
from statistics import median


def phase_rows(report):
    """只取主进程，按采样先后保留每轮恢复末尾和静置期间的观测。"""
    if report.get("measurementErrors"):
        raise ValueError("report contains measurement errors")
    count = report["cycles"]
    if count < 1 or len(report["outcomes"]) != count:
        raise ValueError("incomplete load cycles")
    settled = {}
    idle = []
    drained = None
    baseline = None
    created = None
    previous = -1
    for sample in report["samples"]:
        elapsed = sample["elapsedSeconds"]
        if elapsed < previous:
            raise ValueError("samples out of order")
        previous = elapsed
        matches = [p for p in sample["processes"] if p["pid"] == report["rootPid"]]
        if len(matches) != 1:
            raise ValueError("missing or ambiguous server process")
        host = matches[0]
        if created is None:
            created = host["createdAt"]
        if host["createdAt"] != created:
            raise ValueError("server process changed during measurement")
        counts = host["handleTypes"]
        if any(n < 0 for n in counts.values()) or sum(counts.values()) != host["handles"]:
            raise ValueError("handle type totals do not match")
        phase = sample["phase"]
        if phase == "baseline":
            baseline = host
        elif phase.startswith("settled-"):
            settled[int(phase.removeprefix("settled-"))] = host
        elif phase.startswith("idle-"):
            idle.append(host)
        elif phase == "drained":
            drained = host
    if not baseline or not idle or set(settled) != set(range(1, count + 1)):
        raise ValueError("missing baseline, settled cycle or final idle phase")
    return baseline, [settled[i] for i in range(1, count + 1)], idle, drained


def thread_control(before, settled, idle):
    """逐项对照本机 Windows 线程实验。保留不符合对照的差额，不据此判定泄漏。"""
    keys = ("Event", "IRTimer", "Thread", "WaitCompletionPacket")
    base = before["handleTypes"]
    if not all(k in base for k in keys):
        return None

    def compare(host):
        counts = host["handleTypes"]
        events, timers, threads, packets = (counts.get(k, 0) - base[k] for k in keys)
        # 对照中，每个工作线程保留 6 个句柄，首次使用 TCP 后另有一对事件与线程句柄。
        pairs = threads - packets
        expected = 6 * packets + 2 * pairs
        return {
            "packetDelta": packets, "additionalPairs": pairs,
            "timerResidual": timers - 2 * packets,
            "eventResidual": events - 2 * packets - pairs,
            "fileDelta": counts.get("File", 0) - base.get("File", 0),
            "otherDelta": host["handles"] - before["handles"] - expected,
        }

    cycles = [compare(host) for host in settled]
    end = compare(idle[-1])
    return {
        "settled": cycles, "final": end,
        "alignedCycles": sum(row["timerResidual"] == row["eventResidual"] == 0 for row in cycles),
    }


def summarize(report):
    before, settled, idle, drained = phase_rows(report)
    rows = [before, *settled, *idle]
    types = sorted(set().union(*(r["handleTypes"] for r in rows)))
    width = max(1, min(5, len(settled) // 2))

    def stats(get):
        # 以轮次末尾的中位数比较早期与后期，避免采样频率偏重某一轮。
        early = median(get(r) for r in settled[:width])
        late = median(get(r) for r in settled[-width:])
        return {
            "baseline": get(before), "earlyMedian": early, "lateMedian": late,
            "settledDelta": late - early, "idleMin": min(map(get, idle)),
            "idleMax": max(map(get, idle)), "final": get(idle[-1]),
            "net": get(idle[-1]) - get(before),
        }

    result = {
        "cycles": len(settled), "window": width, "samples": len(report["samples"]),
        "idleSamples": len(idle), "idleSeconds": report["idleSeconds"],
        "metrics": {name: stats(lambda r: r[name]) for name in
                    ("handles", "threads", "tcpConnections", "workingSetBytes", "privateBytes")},
        "handleTypes": {k: stats(lambda r: r["handleTypes"].get(k, 0)) for k in types},
        "threadControl": thread_control(before, settled, idle),
    }
    if drained:
        # 断开续租连接属于单独实验。常规静置末尾的读数继续使用原口径。
        result["afterDisconnect"] = {
            "handles": drained["handles"], "tcpConnections": drained["tcpConnections"],
            "tcpListeners": drained["tcpListeners"], "fileHandles": drained["handleTypes"].get("File", 0),
        }
    return result


def render(summary):
    print(f"Cycles: {summary['cycles']}, samples: {summary['samples']}, "
          f"median window: {summary['window']} cycles, "
          f"idle: {summary['idleSeconds']} s ({summary['idleSamples']} samples)")
    print(f"{'Metric':<27} {'Base':>10} {'Early':>12} {'Late':>12} {'Idle min':>12} {'Idle max':>12} {'End':>12} {'Delta':>12}")
    for group in ("metrics", "handleTypes"):
        for name, values in summary[group].items():
            print(f"{name:<27} {values['baseline']:>10} {values['earlyMedian']:>12} "
                  f"{values['lateMedian']:>12} {values['idleMin']:>12} {values['idleMax']:>12} "
                  f"{values['final']:>12} {values['net']:>+12}")
    control = summary["threadControl"]
    if control:
        end = control["final"]
        print(f"Windows control: {control['alignedCycles']}/{summary['cycles']} settled cycles "
              f"match the timer/event pattern. End residuals: timers {end['timerResidual']:+}, "
              f"events {end['eventResidual']:+}, total beyond model {end['otherDelta']:+} "
              f"(includes files {end['fileDelta']:+}).")
    if end := summary.get("afterDisconnect"):
        print(f"After client disconnect: {end['handles']} handles, "
              f"{end['fileHandles']} File, {end['tcpConnections']} TCP entries "
              f"({end['tcpListeners']} listening).")


def main():
    parser = argparse.ArgumentParser(description="Summarize MusicFS Windows resource test samples.")
    parser.add_argument("report", type=Path)
    parser.add_argument("--json", action="store_true", help="Print a machine-readable summary.")
    args = parser.parse_args()
    try:
        summary = summarize(json.loads(args.report.read_text(encoding="utf-8-sig")))
    except (KeyError, TypeError, ValueError, OSError) as error:
        parser.error(f"Invalid resource report: {error}")
    if args.json:
        print(json.dumps(summary, indent=2))
    else:
        render(summary)


if __name__ == "__main__":
    main()
