load("@tether//discussion.star", "all_pass", "converged", "can_stop")

META = {
    "STANCE": "text",
    "CONFIDENCE": ["high", "medium", "low"],
    "STATUS": ["CONTINUE", "PASS", "BLOCKED"],
}

def run(room):
    room.stage("独立盲答")
    room.ask(
        room.participants,
        "请独立分析当前议题，给出你的方案、核心依据与风险评估，不要猜测他人观点。",
        see = "none",
        outputs = META,
    )
    room.stage("交叉质询")
    while True:
        res = room.ask(
            room.participants,
            "请阅读其他成员的新发言，逐条回应具体论点并给出代码路径、事实或逻辑依据；没有实质反证不轻易改变原立场；若无新观点请将 STATUS 设为 PASS。",
            outputs = META,
        )
        if can_stop(room) and (all_pass(res) or converged(res, "STANCE")):
            return

def finale(room):
    room.stage("主席总结")
    room.ask(
        room.chair,
        "作为主席，请综合全过程分三节输出定稿：1) 已达成共识；2) 仍有分歧的点与各方最强证据；3) 综合建议与下一步。",
        see = "all",
    )
