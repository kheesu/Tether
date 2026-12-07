load("@tether//discussion.star", "all_pass", "converged", "can_stop")

META = {
    "STANCE": "text",
    "CONFIDENCE": ["high", "medium", "low"],
    "STATUS": ["CONTINUE", "PASS", "BLOCKED"],
}

def run(room):
    authors = room.by_role("author")
    reviewers = room.by_role("reviewer")
    room.stage("方案陈述")
    room.ask(
        authors,
        "请先清晰陈述方案目标、核心设计与需要重点评审的风险点。",
        see = "none",
        outputs = META,
        parallel = False,
    )
    room.stage("独立盲审")
    room.ask(
        reviewers,
        "请基于主讲人的方案陈述进行独立评审（此时看不到其他评审者意见），列出阻塞项、风险与改进建议。",
        see = "new",
        outputs = META,
        parallel = True,
    )
    room.stage("答辩复审")
    while True:
        res = room.ask(
            authors + reviewers,
            "主讲人逐条回应评审意见，评审者复核并明确是否仍有阻塞项；无新问题且无阻塞项请将 STATUS 设为 PASS。",
            outputs = META,
        )
        if can_stop(room) and (all_pass(res) or converged(res, "STANCE")):
            return

def finale(room):
    room.stage("评审结论")
    room.ask(
        room.chair,
        "请整理本次评审结论清单：1) 已确认采纳的修改项；2) 仍有分歧或待决策事项与各方证据；3) 评审结论与下一步。",
        see = "all",
    )
