#!/usr/bin/env python3
"""Offline enumeration for the RSS and config models in invariants.md."""

from collections import deque
from dataclasses import dataclass, replace
from itertools import product


def require(condition, context):
    if not condition:
        raise AssertionError(context)


def explore(initial, successors, check_edge, goals):
    """Visit the complete finite graph and retain shortest witness traces."""
    parents = {initial: None}
    queue = deque([(initial, 0)])
    reached = {}
    edge_count = max_depth = 0
    while queue:
        state, depth = queue.popleft()
        max_depth = max(max_depth, depth)
        for name, goal in goals:
            if name not in reached and goal(state):
                reached[name] = state
        for action, next_state in successors(state):
            edge_count += 1
            check_edge(state, action, next_state)
            if next_state not in parents:
                parents[next_state] = (state, action)
                queue.append((next_state, depth + 1))

    traces = {}
    for name, _ in goals:
        require(name in reached, f"missing expected counterexample: {name}")
        state = reached[name]
        actions = []
        while parents[state] is not None:
            state, action = parents[state]
            actions.append(action)
        traces[name] = (" -> ".join(reversed(actions)), reached[name])
    return len(parents), edge_count, max_depth, traces


def change_slot(slots, index, value):
    return slots[:index] + (value,) + slots[index + 1:]


@dataclass(frozen=True)
class RSSState:
    jobs: tuple[str, str]
    memory: bool = False
    disk: bool = False
    delivered: tuple[int, int] = (0, 0)  # mail, one Telegram chat
    restarted: bool = False
    lost_on_restart: bool = False
    save_failed: bool = False
    notify_failed: bool = False


def rss_steps(state, matched, enabled):
    if state.jobs == ("done", "waiting"):
        yield "start B", replace(state, jobs=("done", "lookup"))
        yield "restart; start B", replace(
            state, jobs=("done", "lookup"), memory=state.disk, restarted=True,
            lost_on_restart=state.memory and not state.disk,
        )

    for index, stage in enumerate(state.jobs):
        job = "AB"[index]

        def move(stage, **changes):
            return replace(state, jobs=change_slot(state.jobs, index, stage), **changes)

        if stage == "lookup":
            if state.memory:
                yield f"{job} skip cached", move("final-save")
            elif matched:
                yield f"{job} miss", move("notify")
            else:
                yield f"{job} miss, unmatched", move("mark-unmatched")
        elif stage == "notify":
            # Each enabled channel can succeed, fail before delivery, or
            # deliver and still report an error. A disabled channel does nothing.
            choices = [
                ("ok", "fail", "delivered-error") if on else ("off",)
                for on in enabled
            ]
            for mail, chat in product(*choices):
                delivered = tuple(
                    count + int(outcome in ("ok", "delivered-error"))
                    for count, outcome in zip(state.delivered, (mail, chat))
                )
                errors = ("fail", "delivered-error")
                failed = mail in errors or chat in errors
                next_stage = "final-save" if failed else "mark-match"
                result = "error" if failed else "ok"
                yield f"{job} notify {result} (mail={mail},chat={chat})", move(
                    next_stage, delivered=delivered, notify_failed=state.notify_failed or failed,
                )
        elif stage == "mark-unmatched":
            yield f"{job} mark unmatched", move("final-save", memory=True)
        elif stage == "mark-match":
            yield f"{job} mark matched", move("early-save", memory=True)
        elif stage in ("early-save", "final-save"):
            next_stage = "final-save" if stage == "early-save" else "done"
            yield f"{job} {stage} ok", move(next_stage, disk=state.memory)
            yield f"{job} {stage} fail", move(next_stage, save_failed=True)


def check_rss_edge(before, action, after, parallel):
    context = (before, action, after)
    if action == "restart; start B":
        require(after.memory == before.disk, context)
    elif " mark " in action:
        require(after.memory, context)
    else:
        require(after.memory == before.memory, context)
    if "save ok" in action:
        require(after.disk == before.memory, context)
    else:
        require(after.disk == before.disk, context)

    if action.startswith(("A ", "B ")):
        index = "AB".index(action[0])
        stage = before.jobs[index]
        if stage == "lookup" and before.memory:
            require(after.jobs[index] == "final-save", context)
        if "notify error" in action:
            require(after.jobs[index] == "final-save", context)
        if "notify ok" in action:
            require(after.jobs[index] == "mark-match", context)
        if "off,chat=off" in action:
            require(after.delivered == before.delivered, context)
    if " notify " not in action:
        require(after.delivered == before.delivered, context)
    require(all(0 <= count <= 2 for count in after.delivered), context)
    if not parallel and not after.restarted and not after.notify_failed:
        require(all(count <= 1 for count in after.delivered), context)


def duplicate_mail(state):
    return state.jobs == ("done", "done") and state.delivered[0] == 2 and state.disk


def overlap_witness(state):
    return (
        duplicate_mail(state) and state.delivered[1] == 2
        and not state.save_failed and not state.notify_failed
    )


def partial_witness(state):
    return (
        duplicate_mail(state) and state.delivered[1] == 1
        and not state.restarted and not state.save_failed
    )


def restart_witness(state):
    return (
        duplicate_mail(state) and state.delivered[1] == 2
        and state.lost_on_restart and not state.notify_failed
    )


def run_rss():
    totals = [0, 0, 0]
    for parallel, matched, mail, chat in product((False, True), repeat=4):
        # Skip equivalent enabled profiles for the unmatched item.
        if not matched and (mail or chat):
            continue
        initial = RSSState(("lookup", "lookup" if parallel else "waiting"))
        goals = []
        if matched and mail and chat:
            if parallel:
                goals.append(("RSS-07 overlapping checks", overlap_witness))
            else:
                goals.extend([
                    ("RSS-07 partial delivery, later poll", partial_witness),
                    ("RSS-07 both saves fail, then restart", restart_witness),
                ])
        states, edges, depth, traces = explore(
            initial,
            lambda s: rss_steps(s, matched, (mail, chat)),
            lambda before, action, after: check_rss_edge(before, action, after, parallel),
            goals,
        )
        totals[0] += states
        totals[1] += edges
        totals[2] = max(totals[2], depth)
        for name, (trace, state) in traces.items():
            mail_count, chat_count = state.delivered
            print(f"{name}: {trace} [mail={mail_count}, chat={chat_count}]")
    print("RSS-06 PASS: 10 scenarios, 1 key, 2 polls, 2 channels, at most 1 restart")
    print(f"RSS: {totals[0]} states, {totals[1]} transitions, BFS max shortest depth {totals[2]}")


@dataclass(frozen=True)
class ConfigState:
    memory: int = 0
    disk: int = 0
    # stage and snapshot revision, one tuple per writer
    writers: tuple[tuple[str, int], ...] = (("mutate", 0), ("mutate", 0))


def config_steps(state):
    for index, (stage, snapshot) in enumerate(state.writers):
        writer = "AB"[index]

        def move(stage, snapshot, **changes):
            writers = change_slot(state.writers, index, (stage, snapshot))
            return replace(state, writers=writers, **changes)

        if stage == "mutate":
            version = state.memory + 1
            yield f"{writer} mutate v{version}", move("snapshot", 0, memory=version)
        elif stage == "snapshot":
            yield f"{writer} snapshot v{state.memory}", move("replace", state.memory)
        elif stage == "replace":
            yield f"{writer} replace v{snapshot}", move("ok", snapshot, disk=snapshot)
            yield f"{writer} save fails", move("failed", snapshot)


def check_config_edge(before, action, after):
    context = (before, action, after)
    index = "AB".index(action[0])
    stage, snapshot = before.writers[index]
    outcome, new_snapshot = after.writers[index]
    if stage == "mutate":
        require(after.memory == before.memory + 1, context)
    else:
        require(after.memory == before.memory, context)
    if stage == "snapshot":
        require(new_snapshot == before.memory, context)
    if outcome == "ok":
        require(stage == "replace" and after.disk == snapshot, context)
    else:
        require(after.disk == before.disk, context)
    require(0 <= after.disk <= after.memory <= 2, context)


def run_config():
    def failed_save(state):
        return state.memory == 1 and state.disk == 0 and state.writers[0][0] == "failed"

    def stale_snapshot(state):
        return (
            state.memory == 2 and state.disk == 1
            and all(stage == "ok" for stage, _ in state.writers)
        )

    goals = [
        ("CFG-04 failed save", failed_save),
        ("CFG-05 stale snapshot", stale_snapshot),
    ]
    states, edges, depth, traces = explore(ConfigState(), config_steps, check_config_edge, goals)
    print("CFG-03 PASS: 2 writers, 3 revisions, 2 outcomes per save")
    print(f"Config: {states} states, {edges} transitions, BFS max shortest depth {depth}")
    for name, (trace, state) in traces.items():
        print(f"{name}: {trace} [memory=v{state.memory}, disk=v{state.disk}]")


if __name__ == "__main__":
    run_rss()
    run_config()
