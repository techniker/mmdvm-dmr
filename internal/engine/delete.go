package engine

import (
	"fmt"
	"strings"
)

// Deletion of stored records. Every deletion is audited and announced to all
// clients so their lists update live.

// DeleteCalls removes calls and their recordings. Calls still in progress are
// skipped. It returns the IDs actually deleted.
func (e *Engine) DeleteCalls(ids []string, user string) []string {
	e.mu.Lock()
	live := map[string]bool{}
	for _, c := range e.chans {
		if c.call != nil && c.call.rec != nil {
			live[c.call.rec.ID] = true
		}
	}
	e.mu.Unlock()
	var del []string
	for _, id := range dedupe(ids) {
		if live[id] {
			continue
		}
		if e.st.DeleteCalls([]string{id}) > 0 {
			del = append(del, id)
		}
	}
	if len(del) > 0 {
		e.st.Audit(user, "calls deleted", fmt.Sprint(len(del)), strings.Join(del, ","))
		e.Emit("calls_deleted", del)
	}
	return del
}

// DeleteSubscribers removes radios from the directory (with their position
// history). A radio that is heard again reappears.
func (e *Engine) DeleteSubscribers(ids []uint32, user string) []uint32 {
	var del []uint32
	seen := map[uint32]bool{}
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		if e.st.DeleteSubscribers([]uint32{id}) > 0 {
			del = append(del, id)
		}
	}
	if len(del) > 0 {
		e.mu.Lock()
		for _, id := range del {
			delete(e.arsSeen, id)
			delete(e.bms, id)
		}
		e.mu.Unlock()
		e.st.Audit(user, "radios deleted", fmt.Sprint(len(del)), fmt.Sprint(del))
		e.Emit("subscribers_deleted", del)
	}
	return del
}

// DeleteMessages removes single messages; pending deliveries are abandoned.
func (e *Engine) DeleteMessages(ids []string, user string) []string {
	var del []string
	for _, id := range dedupe(ids) {
		e.mu.Lock()
		delete(e.msgs, id)
		e.mu.Unlock()
		if e.st.DeleteMessages([]string{id}) > 0 {
			del = append(del, id)
		}
	}
	if len(del) > 0 {
		e.st.Audit(user, "messages deleted", fmt.Sprint(len(del)), "")
		e.Emit("messages_deleted", map[string]any{"ids": del})
	}
	return del
}

// DeleteThread removes the whole conversation with a radio or talkgroup.
func (e *Engine) DeleteThread(peer uint32, group bool, user string) int {
	e.mu.Lock()
	for id, om := range e.msgs {
		p := om.msg.Dst
		if om.msg.Direction == "in" && !om.msg.Group {
			p = om.msg.Src
		}
		if p == peer && om.msg.Group == group {
			delete(e.msgs, id)
		}
	}
	e.mu.Unlock()
	n := e.st.DeleteThread(peer, group)
	if n > 0 {
		e.st.Audit(user, "message thread deleted", fmtID(peer), fmt.Sprintf("%d messages", n))
		e.Emit("messages_deleted", map[string]any{"peer": peer, "group": group})
	}
	return n
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	out := ids[:0:0]
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
