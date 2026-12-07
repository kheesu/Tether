package session

import (
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

// The conversation's slash commands live only in memory: the agent tells
// them again whenever its process starts.

// commandsChanged takes the slash commands the agent offers now.
func (s *Session) commandsChanged(list []*nodev1.SlashCommand) {
	s.commands = list
	s.mgr.publish(&nodev1.Event{Kind: &nodev1.Event_Commands{Commands: &nodev1.SessionCommandsChanged{
		Session:  s.data.Name,
		Commands: cloneCommands(list),
	}}})
}

func cloneCommands(list []*nodev1.SlashCommand) []*nodev1.SlashCommand {
	out := make([]*nodev1.SlashCommand, len(list))
	for i, c := range list {
		out[i] = proto.Clone(c).(*nodev1.SlashCommand)
	}
	return out
}
