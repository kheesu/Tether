load("@tether//discussion.star", "can_stop")

def _pick_least_spoken(members, counts):
    best = members[0]
    best_cnt = counts[best.id]
    for m in members[1:]:
        if counts[m.id] < best_cnt:
            best = m
            best_cnt = counts[m.id]
    return best

def _find_member(members, mid):
    for m in members:
        if m.id == mid:
            return m
    return None

def run(room):
    host = room.chair
    members = room.by_role("member")
    member_ids = [m.id for m in members]
    member_desc = ", ".join(["%s（%s）" % (m.name, m.id) for m in members])
    host_outputs = {"NEXT": member_ids, "DONE": "bool"}

    counts = {m.id: 0 for m in members}
    last_next = None
    step = 0

    room.stage("主持讨论")
    while True:
        step = step + 1
        if step == 1:
            prompt = "请先简要拆解当前议题、列出最关键的讨论焦点，并在 NEXT 中点名第一位发言成员（可选：%s），DONE 设为 false。" % member_desc
            see_arg = "none"
        else:
            prompt = "请结合最新发言推进议程：若关键问题已充分收敛请将 DONE 设为 true；否则提出下一个具体问题并在 NEXT 中点名下一位发言成员（可选：%s）。" % member_desc
            see_arg = "new"

        h = room.ask(host, prompt, see = see_arg, outputs = host_outputs)
        done = h[0].fields["DONE"] if h else False
        nxt_id = h[0].fields["NEXT"] if h else None

        if step > 1 and can_stop(room) and done == True:
            return
        if can_stop(room) and nxt_id != None and nxt_id == last_next:
            return

        target = _find_member(members, nxt_id) if nxt_id != None else None
        if target == None:
            target = _pick_least_spoken(members, counts)

        last_next = target.id
        room.ask(
            target,
            "主持人已点名你发言，请紧扣主持人提出的问题与最新讨论进展给出清晰、有依据的回应。",
            see = "new",
        )
        counts[target.id] = counts[target.id] + 1

def finale(room):
    room.stage("主持总结")
    room.ask(
        room.chair,
        "作为主持人，请回顾整场讨论并分三节输出定稿：1) 核心共识；2) 关键权衡与未决风险；3) 建议行动项。",
        see = "all",
    )
