load("@tether//discussion.star", "all_pass", "can_stop")

META = {
    "STANCE": "text",
    "CONFIDENCE": ["high", "medium", "low"],
    "STATUS": ["CONTINUE", "PASS", "BLOCKED"],
}

def run(room):
    debaters = room.by_role("pro") + room.by_role("con")
    room.stage("独立立论")
    room.ask(
        debaters,
        "请按你的辩方立场独立立论，给出核心主张、关键证据与边界条件。",
        see = "none",
        outputs = META,
    )
    room.stage("交锋质询")
    while True:
        res = room.ask(
            debaters,
            "针对对方最新论点逐条质询与反驳，严禁无新证据附和；若已充分陈述无新增论据请将 STATUS 设为 PASS。",
            outputs = META,
        )
        if can_stop(room) and all_pass(res):
            return

def finale(room):
    room.stage("裁判裁决")
    room.ask(
        room.chair,
        "作为中立裁判，请审阅正反双方的完整交锋轨迹，分节输出：1) 双方共识；2) 核心争议与双方最强证据；3) 最终裁决与采纳建议。",
        see = "all",
    )
