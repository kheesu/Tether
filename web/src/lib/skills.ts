import { create } from "@bufbuild/protobuf";
import { useEffect, useState } from "react";

import { SlashCommandSchema, type SlashCommand } from "@trizano/proto/node/v1/agent";
import type { Skill } from "@trizano/proto/node/v1/session";

import { nodeApi } from "~/rpc/client";
import { tr } from "~/lib/i18n";

const skillCache = new Map<string, Skill[]>();

/** Fetches cross-agent SKILL.md skills discovered for a node workspace. */
export function useWorkspaceSkills(nodeId: string | undefined, workspace: string | undefined): Skill[] {
  const key = nodeId && workspace ? `${nodeId}/${workspace}` : "";
  const [skills, setSkills] = useState<Skill[]>(() => (key ? (skillCache.get(key) ?? []) : []));

  useEffect(() => {
    if (!nodeId || !workspace || !key) {
      setSkills([]);
      return;
    }
    let cancelled = false;
    setSkills(skillCache.get(key) ?? []);
    const rpc = nodeApi(nodeId).sessions.listSkills;
    if (!rpc) return;
    void rpc({ workspace })
      .then((res) => {
        if (cancelled) return;
        skillCache.set(key, res.skills);
        setSkills(res.skills);
      })
      .catch(() => {
        // Older nodes without ListSkills simply fall back to native agent commands.
      });
    return () => {
      cancelled = true;
    };
  }, [nodeId, workspace, key]);

  return skills;
}

/** Merges discovered cross-agent SKILL.md skills into an agent's slash commands without duplicates. */
export function mergeSkillCommands(commands: SlashCommand[], skills: Skill[]): SlashCommand[] {
  if (skills.length === 0) return commands;
  const seen = new Set<string>();
  for (const c of commands) {
    seen.add(c.name.toLowerCase());
    for (const a of c.aliases) seen.add(a.toLowerCase());
  }
  const extra: SlashCommand[] = [];
  for (const sk of skills) {
    const k = sk.name.toLowerCase();
    if (seen.has(k)) continue;
    seen.add(k);
    const tag = sk.source === "workspace" ? tr("[Workspace skill]") : tr("[Global skill]");
    extra.push(
      create(SlashCommandSchema, {
        name: sk.name,
        description: sk.description ? `${tag} ${sk.description}` : tag,
        argumentHint: sk.argumentHint,
      }),
    );
  }
  return extra.length > 0 ? [...commands, ...extra] : commands;
}
