# 自定义讨论模式骨架：修改阶段、可见范围（see）和结构化字段（outputs）即可定制流程。
# 运行 `tether-node discuss modes --guide` 查看全部原语说明。
load("@tether//discussion.star", "all_pass", "can_stop")

META = {
    "STANCE": "text",
    "STATUS": ["CONTINUE", "PASS"],
}

def run(room):
    # 第一阶段：全员独立盲答，互不可见
    room.stage("首轮观点")
    room.ask(
        room.participants,
        "请独立分析当前议题，给出你的核心观点与依据。",
        see = "none",
        outputs = META,
    )

    # 第二阶段：基于增量新发言继续讨论，全员 PASS 或达到 maxRounds 后进入总结
    room.stage("深入讨论")
    while True:
        res = room.ask(
            room.participants,
            "请结合其他成员的新发言补充或回应；若无新观点请将 STATUS 设为 PASS。",
            outputs = META,
        )
        if can_stop(room) and all_pass(res):
            return

def finale(room):
    # 收尾阶段：由主席看到全过程发言并输出最终结论
    room.stage("总结定稿")
    room.ask(
        room.chair,
        "作为主席，请综合全过程输出最终结论与建议。",
        see = "all",
    )
