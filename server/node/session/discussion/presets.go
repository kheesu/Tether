// Package discussion implements the Starlark-scripted multi-agent discussion
// room engine (driver.Conn + driver.Steerer + driver.WatchReceiver).
package discussion

import (
	"fmt"
	"strings"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// NormalizeAndValidateConfig validates a user-supplied DiscussionConfig at the
// trust boundary against a resolved DiscussionMode, assigns default
// ids/names/roles/chair, freezes the mode snapshot, and returns a cloned
// normalized config.
func NormalizeAndValidateConfig(raw *nodev1.DiscussionConfig, mode *nodev1.DiscussionMode, localNodeID string, resolveAgentTitle func(agentID string) (string, error)) (*nodev1.DiscussionConfig, error) {
	cfg := proto.Clone(raw).(*nodev1.DiscussionConfig)
	cfg.Preset = mode.Id
	cfg.ModeSnapshot = proto.Clone(mode).(*nodev1.DiscussionMode)

	if len(cfg.Participants) < 2 {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("A discussion room needs at least 2 participants"))
	}
	if cfg.MaxRounds < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("max_rounds can't be negative"))
	}
	if cfg.MaxRounds == 0 {
		cfg.MaxRounds = mode.GetDefaults().GetMaxRounds()
	}
	if cfg.MaxWallSeconds < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("max_wall_seconds can't be negative"))
	}
	if cfg.MaxWallSeconds == 0 {
		cfg.MaxWallSeconds = mode.GetDefaults().GetMaxWallSeconds()
	}
	if cfg.MaxCostUsd < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("max_cost_usd can't be negative"))
	}
	if cfg.MaxCostUsd == 0 {
		cfg.MaxCostUsd = mode.GetDefaults().GetMaxCostUsd()
	}

	seenIDs := make(map[string]bool, len(cfg.Participants))
	roleCounts := make(map[string]int, len(mode.Roles))
	nameCounts := make(map[string]int, len(cfg.Participants))

	for i, p := range cfg.Participants {
		if p == nil {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Participant #%d can't be empty"), i+1)
		}
		// Server-owned binding fields must never be accepted from clients at creation time.
		p.Session = ""
		p.LastSeenRev = 0
		p.SeenEntryIds = nil
		p.Agent = strings.TrimSpace(p.Agent)
		if p.Agent == "" {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Participant #%d has no agent"), i+1)
		}
		if p.Agent == "discussion" {
			return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("A discussion room can't have another discussion room as a participant"))
		}
		if p.NodeId != "" && p.NodeId != localNodeID {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("This version only supports participants on the discussion room's node (got node %q)"), p.NodeId)
		}
		agentTitle, err := resolveAgentTitle(p.Agent)
		if err != nil {
			return nil, err
		}

		p.Id = strings.TrimSpace(p.Id)
		if p.Id == "" {
			p.Id = fmt.Sprintf("p%d", i+1)
		}
		if seenIDs[p.Id] {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Duplicate participant ID %q"), p.Id)
		}
		seenIDs[p.Id] = true

		p.Role = strings.TrimSpace(p.Role)
		if p.Role != "" {
			roleSpec, ok := ModeRole(mode, p.Role)
			if !ok {
				return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Mode %s doesn't support the role %q"), mode.Id, p.Role)
			}
			roleCounts[roleSpec.Id]++
		}

		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" {
			base := agentTitle
			if base == "" {
				base = p.Agent
			}
			nameCounts[base]++
			if nameCounts[base] > 1 {
				p.Name = fmt.Sprintf("%s #%d", base, nameCounts[base])
			} else {
				p.Name = base
			}
		}
	}

	for _, p := range cfg.Participants {
		if p.Role != "" {
			continue
		}
		assigned := pickDefaultRole(mode.Roles, roleCounts)
		p.Role = assigned
		roleCounts[assigned]++
	}

	for _, r := range mode.Roles {
		cnt := roleCounts[r.Id]
		label := r.Label
		if label == "" {
			label = r.Id
		}
		if cnt < int(r.MinCount) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Mode %s's \"%s\" role needs at least %d participants (currently %d)"), mode.Title, label, r.MinCount, cnt)
		}
		if r.MaxCount > 0 && cnt > int(r.MaxCount) {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("Mode %s's \"%s\" role allows at most %d participants (currently %d)"), mode.Title, label, r.MaxCount, cnt)
		}
	}

	cfg.ChairParticipantId = strings.TrimSpace(cfg.ChairParticipantId)
	if cfg.ChairParticipantId != "" {
		if !seenIDs[cfg.ChairParticipantId] {
			return nil, connect.Errorf(connect.CodeInvalidArgument, l10n.T("The chosen chair participant %q doesn't exist"), cfg.ChairParticipantId)
		}
	} else {
		for _, p := range cfg.Participants {
			if r, ok := ModeRole(mode, p.Role); ok && r.IsChair {
				cfg.ChairParticipantId = p.Id
				break
			}
		}
		if cfg.ChairParticipantId == "" {
			cfg.ChairParticipantId = cfg.Participants[0].Id
		}
	}

	return cfg, nil
}

func pickDefaultRole(roles []*nodev1.DiscussionRole, counts map[string]int) string {
	for _, r := range roles {
		if counts[r.Id] < int(r.MinCount) {
			return r.Id
		}
	}
	for _, r := range roles {
		if r.MaxCount == 0 || counts[r.Id] < int(r.MaxCount) {
			return r.Id
		}
	}
	return roles[0].Id
}
