package harness

import (
	"encoding/binary"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AgyGeneration is what one gen_metadata record of an Antigravity conversation
// says about a single model call. Google doesn't document the format: the field
// numbers were read off the CLI's own databases (see REGRESSIONS.md:
// "Antigravity's conversation stats are undocumented protobuf").
type AgyGeneration struct {
	Model string // the model id with its effort level, e.g. "gemini-4-helium"

	// The usage message. Its fields 1 and 6 look like small token counts but
	// are the numbers of the model and the provider.
	Input      int64 // field 2: prompt tokens not read from the cache
	CacheWrite int64 // field 4: never seen filled in
	CacheRead  int64 // field 5
	Reasoning  int64 // field 9
	Text       int64 // field 10: the answer, without the reasoning

	steps []uint64 // the steps the call produced, which carry its time
}

// ParseAgyGeneration decodes a gen_metadata blob, or the start of one. ok is
// false when it holds no usage message: the call failed, or the message lies
// past the part given.
func ParseAgyGeneration(blob []byte) (g AgyGeneration, ok bool) {
	walkProto(blob, func(f protoField) bool {
		switch {
		case f.num == 1 && f.wire == 2 && !ok:
			walkProto(f.sub, func(s protoField) bool {
				switch {
				case s.num == 4 && s.wire == 2:
					ok = g.readUsage(s.sub)
				case s.num == 19 && s.wire == 2:
					g.Model = string(s.sub)
				}
				return true
			})
		case f.num == 2 && f.wire == 2:
			for b := f.sub; len(b) > 0; {
				v, n := binary.Uvarint(b)
				if n <= 0 {
					break
				}
				g.steps, b = append(g.steps, v), b[n:]
			}
		}
		return true
	})
	return g, ok
}

func (g *AgyGeneration) readUsage(b []byte) bool {
	found := false
	walkProto(b, func(f protoField) bool {
		if f.wire != 0 {
			return true
		}
		var to *int64
		switch f.num {
		case 2:
			to = &g.Input
		case 4:
			to = &g.CacheWrite
		case 5:
			to = &g.CacheRead
		case 9:
			to = &g.Reasoning
		case 10:
			to = &g.Text
		default:
			return true
		}
		*to, found = int64(f.val), true
		return true
	})
	return found
}

// AgyCalls reads the model calls of one saved Antigravity conversation. A call
// has no time of its own, so it gets that of the first step it produced, or of
// the call before it.
func AgyCalls(stateHome, id string) ([]UsageCall, error) {
	path := AgyConversationFor(stateHome, id)
	if path == "" {
		return nil, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	db, err := openAgyDB(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	times := map[uint64]time.Time{}
	rows, err := db.Query(`SELECT idx, metadata FROM steps WHERE metadata IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var idx uint64
		var meta []byte
		if err := rows.Scan(&idx, &meta); err != nil {
			rows.Close()
			return nil, err
		}
		walkProto(meta, func(f protoField) bool {
			if f.num != 1 || f.wire != 2 {
				return true
			}
			walkProto(f.sub, func(s protoField) bool {
				if s.num == 1 && s.wire == 0 {
					times[idx] = time.Unix(int64(s.val), 0)
				}
				return s.num != 1
			})
			return false
		})
	}
	if err := closeRows(rows); err != nil {
		return nil, err
	}

	rows, err = db.Query(`SELECT idx, data FROM gen_metadata ORDER BY idx`)
	if err != nil {
		return nil, err
	}
	var calls []UsageCall
	var last time.Time
	for rows.Next() {
		var idx string
		var blob []byte
		if err := rows.Scan(&idx, &blob); err != nil {
			rows.Close()
			return nil, err
		}
		g, ok := ParseAgyGeneration(blob)
		for _, step := range g.steps {
			if at, found := times[step]; found {
				last = at
				break
			}
		}
		if !ok {
			continue
		}
		at := last
		if at.IsZero() {
			at = info.ModTime()
		}
		calls = append(calls, UsageCall{
			ID: id + ":" + idx, Conversation: id, At: at, Model: g.Model,
			Input: g.Input, CacheRead: g.CacheRead, CacheWrite: g.CacheWrite,
			Output: g.Reasoning + g.Text, Reasoning: g.Reasoning,
		})
	}
	return calls, closeRows(rows)
}

// AgyConversationsIn lists the Antigravity conversations held in dir or under
// it, from the CLI's own list of them. Only ids and folders are read.
func AgyConversationsIn(stateHome, dir string) ([]string, error) {
	base := agyConversationsFor(stateHome)
	if base == "" || dir == "" {
		return nil, nil
	}
	path := filepath.Join(filepath.Dir(base), "conversation_summaries.db")
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	db, err := openAgyDB(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT conversation_id, COALESCE(workspace_uris, '') FROM conversation_summaries ORDER BY conversation_id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id, list string
		if err := rows.Scan(&id, &list); err != nil {
			rows.Close()
			return nil, err
		}
		var uris []string
		if json.Unmarshal([]byte(list), &uris) != nil {
			continue
		}
		for _, uri := range uris {
			if u, err := url.Parse(uri); err == nil && u.Scheme == "file" && within(u.Path, dir) {
				ids = append(ids, id)
				break
			}
		}
	}
	return ids, closeRows(rows)
}

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	path, dir = filepath.Clean(path), filepath.Clean(dir)
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// protoField is one field of a protobuf message.
type protoField struct {
	num, wire, val uint64
	sub            []byte
}

// walkProto visits the fields of a protobuf message in order until visit
// returns false. Malformed or cut-off input ends the walk.
func walkProto(b []byte, visit func(protoField) bool) {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return
		}
		b = b[n:]
		f := protoField{num: tag >> 3, wire: tag & 7}
		size := uint64(0)
		switch f.wire {
		case 0:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return
			}
			f.val, b = v, b[n:]
		case 1:
			size = 8
		case 2:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return
			}
			size, b = v, b[n:]
		case 5:
			size = 4
		default:
			return
		}
		if size > uint64(len(b)) {
			return
		}
		f.sub, b = b[:size], b[size:]
		if !visit(f) {
			return
		}
	}
}
