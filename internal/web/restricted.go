package web

import "sixtopia.net/mmdvm-dmr/internal/model"

// Remote monitor calls (Call.Restricted) and the commands that start them are
// known to administrators only. Everybody else sees a busy channel.

func isAdmin(u *model.User) bool {
	return u != nil && model.RoleRank(u.Role) >= model.RoleRank("admin")
}

// visibleCall loads a call; one the user may not know of does not exist.
func (s *Server) visibleCall(id string, u *model.User) (model.Call, bool) {
	c, ok := s.st.Call(id)
	if !ok || c.Restricted && !isAdmin(u) {
		return model.Call{}, false
	}
	return c, true
}

func hideCall(c model.Channel) model.Channel {
	if c.Call != nil && c.Call.Restricted {
		c.Call = nil
	}
	return c
}

// publicChannel removes what anonymous visitors should not see: the owner (a
// user name or the text of an announcement) and the talker alias, which often
// holds the name of the operator. The call is copied, others still use it.
func publicChannel(c model.Channel) model.Channel {
	c.Owner = ""
	if c.Call != nil {
		call := *c.Call
		call.TalkerAlias = ""
		c.Call = &call
	}
	return c
}

func visibleChannels(l []model.Channel, u *model.User) []model.Channel {
	if !isAdmin(u) {
		for i := range l {
			l[i] = hideCall(l[i])
			if u == nil {
				l[i] = publicChannel(l[i])
			}
		}
	}
	return l
}

// visibleEvent adapts an event for users who are not administrators; false
// when they get nothing.
func visibleEvent(ev model.Event) (model.Event, bool) {
	switch d := ev.Data.(type) {
	case model.Channel:
		ev.Data = hideCall(d)
	case model.Command:
		return ev, d.Type != "remote_monitor"
	case model.Call:
		if !d.Restricted {
			return ev, true
		}
		// The call may have been announced before it was recognised.
		return model.Event{Type: "calls_deleted", Data: []string{d.ID}}, ev.Type == "call_update"
	}
	return ev, true
}
