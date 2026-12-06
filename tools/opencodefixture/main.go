// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Aecio Pires

//go:build tools

// Command opencodefixture supports `make opencode-fixture` (plan 7.4, R2, R3):
// it runs a real OpenCode release against a local mock instead of a real
// provider and reads back what OpenCode wrote. Dev-only: never part of the
// release binary.
//
//	opencodefixture mock   -addr :8080       mock LLM endpoint with fixed usage
//	opencodefixture report -db opencode.db   token counts per assistant row and the verdicts
//	opencodefixture dump   -db opencode.db   CREATE TABLE + INSERT script of the OpenCode tables
//
// The mock speaks the OpenAI Responses API (/v1/responses), Chat Completions
// (/v1/chat/completions) and the Anthropic Messages API (/v1/messages), always
// streaming, and reports the same usage on every call (see the constants), so
// the counts OpenCode stores tell how it normalizes input, output and
// reasoning. It needs no key and makes no outbound request.
package main

import (
	"database/sql"
	json "encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Usage reported by the mock on every call.
const (
	mockInput     = 1000 // prompt tokens, cached ones included (OpenAI style)
	mockCached    = 300  // cache reads
	mockOutput    = 200  // completion tokens, reasoning included (OpenAI style)
	mockReasoning = 50   // reasoning part of mockOutput
	mockCacheW    = 40   // Anthropic cache creation
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	addr := fs.String("addr", ":8080", "mock: listen address")
	db := fs.String("db", "opencode.db", "report, dump: OpenCode database")
	tables := fs.String("tables", "project,session_v2,session_message", "dump: comma-separated tables")
	_ = fs.Parse(os.Args[2:])
	var err error
	switch os.Args[1] {
	case "mock":
		log.Printf("mock listening on %s", *addr)
		srv := &http.Server{Addr: *addr, Handler: mockHandler(log.Default()), ReadHeaderTimeout: 10 * time.Second}
		err = srv.ListenAndServe()
	case "report":
		err = report(os.Stdout, *db)
	case "dump":
		err = dump(os.Stdout, *db, strings.Split(*tables, ","))
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "opencodefixture:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: opencodefixture mock|report|dump [flags]")
	os.Exit(2)
}

type obj = map[string]any

// mockHandler serves the three protocols. Unknown GETs (model listings) get
// an empty list.
func mockHandler(l *log.Logger) http.Handler {
	mux := http.NewServeMux()
	stream := func(fn func(w *sse, model string)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Model string `json:"model"`
			}
			body, _ := io.ReadAll(io.LimitReader(r.Body, 8<<20))
			_ = json.Unmarshal(body, &req) // the request body is not needed beyond the model
			l.Printf("POST %s model=%s", r.URL.Path, req.Model)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusOK)
			fn(&sse{w: w}, req.Model)
		}
	}
	mux.HandleFunc("POST /v1/responses", stream(responses))
	mux.HandleFunc("POST /v1/chat/completions", stream(chat))
	mux.HandleFunc("POST /v1/messages", stream(anthropic))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"object":"list","data":[]}`))
	})
	return mux
}

// sse writes server-sent events.
type sse struct{ w http.ResponseWriter }

func (s *sse) event(name string, data any) {
	b, _ := json.Marshal(data)
	if name != "" {
		fmt.Fprintf(s.w, "event: %s\n", name)
	}
	fmt.Fprintf(s.w, "data: %s\n\n", b)
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}

func responses(s *sse, model string) {
	base := obj{"id": "resp_1", "object": "response", "created_at": time.Now().Unix(), "model": model, "status": "in_progress", "output": []any{}}
	item := obj{"id": "msg_x", "type": "message", "role": "assistant", "status": "in_progress", "content": []any{}}
	part := obj{"item_id": "msg_x", "output_index": 0, "content_index": 0}
	with := func(m obj, kv ...any) obj {
		out := maps.Clone(m)
		for i := 0; i+1 < len(kv); i += 2 {
			out[kv[i].(string)] = kv[i+1]
		}
		return out
	}
	done := with(item, "status", "completed", "content", []any{obj{"type": "output_text", "text": "ok", "annotations": []any{}}})
	s.event("response.created", obj{"type": "response.created", "sequence_number": 0, "response": base})
	s.event("response.output_item.added", obj{"type": "response.output_item.added", "sequence_number": 1, "output_index": 0, "item": item})
	s.event("response.content_part.added", with(part, "type", "response.content_part.added", "sequence_number", 2, "part", obj{"type": "output_text", "text": "", "annotations": []any{}}))
	s.event("response.output_text.delta", with(part, "type", "response.output_text.delta", "sequence_number", 3, "delta", "ok", "logprobs", []any{}))
	s.event("response.output_text.done", with(part, "type", "response.output_text.done", "sequence_number", 4, "text", "ok", "logprobs", []any{}))
	s.event("response.output_item.done", obj{"type": "response.output_item.done", "sequence_number": 5, "output_index": 0, "item": done})
	s.event("response.completed", obj{"type": "response.completed", "sequence_number": 6, "response": with(base, "status", "completed", "output", []any{done}, "usage", obj{
		"input_tokens": mockInput, "input_tokens_details": obj{"cached_tokens": mockCached},
		"output_tokens": mockOutput, "output_tokens_details": obj{"reasoning_tokens": mockReasoning},
		"total_tokens": mockInput + mockOutput,
	})})
}

func chat(s *sse, model string) {
	chunk := func(kv obj) obj {
		kv["id"], kv["object"], kv["created"], kv["model"] = "chatcmpl-1", "chat.completion.chunk", time.Now().Unix(), model
		return kv
	}
	s.event("", chunk(obj{"choices": []any{obj{"index": 0, "delta": obj{"role": "assistant", "content": "ok"}, "finish_reason": nil}}}))
	s.event("", chunk(obj{"choices": []any{obj{"index": 0, "delta": obj{}, "finish_reason": "stop"}}}))
	s.event("", chunk(obj{"choices": []any{}, "usage": obj{
		"prompt_tokens": mockInput, "prompt_tokens_details": obj{"cached_tokens": mockCached},
		"completion_tokens": mockOutput, "completion_tokens_details": obj{"reasoning_tokens": mockReasoning},
		"total_tokens": mockInput + mockOutput,
	}}))
	fmt.Fprint(s.w, "data: [DONE]\n\n")
}

func anthropic(s *sse, model string) {
	// Anthropic's input_tokens is already uncached; it has no reasoning count.
	s.event("message_start", obj{"type": "message_start", "message": obj{"id": "msg_a", "type": "message", "role": "assistant", "model": model,
		"content": []any{}, "stop_reason": nil, "stop_sequence": nil,
		"usage": obj{"input_tokens": mockInput, "cache_read_input_tokens": mockCached, "cache_creation_input_tokens": mockCacheW, "output_tokens": 1}}})
	s.event("content_block_start", obj{"type": "content_block_start", "index": 0, "content_block": obj{"type": "text", "text": ""}})
	s.event("content_block_delta", obj{"type": "content_block_delta", "index": 0, "delta": obj{"type": "text_delta", "text": "ok"}})
	s.event("content_block_stop", obj{"type": "content_block_stop", "index": 0})
	s.event("message_delta", obj{"type": "message_delta", "delta": obj{"stop_reason": "end_turn", "stop_sequence": nil}, "usage": obj{"output_tokens": mockOutput}})
	s.event("message_stop", obj{"type": "message_stop"})
}

// row is the metadata of one assistant message as OpenCode 2.x writes it.
type row struct {
	Model struct {
		ID         string `json:"id"`
		ProviderID string `json:"providerID"`
	} `json:"model"`
	Finish string `json:"finish"`
	Tokens *struct {
		Input     int64 `json:"input"`
		Output    int64 `json:"output"`
		Reasoning int64 `json:"reasoning"`
		Cache     struct {
			Read  int64 `json:"read"`
			Write int64 `json:"write"`
		} `json:"cache"`
	} `json:"tokens"`
}

// verdicts explains one row against the mock usage.
func verdicts(r row) (reasoning, input string) {
	t := r.Tokens
	switch {
	case t.Reasoning == mockReasoning && t.Output == mockOutput-mockReasoning:
		reasoning = "output EXCLUDES reasoning"
	case t.Reasoning == mockReasoning && t.Output == mockOutput:
		reasoning = "output INCLUDES reasoning"
	case t.Reasoning == 0 && t.Output == mockOutput:
		reasoning = "no reasoning reported"
	default:
		reasoning = "unexpected counts"
	}
	switch {
	case t.Cache.Read == mockCached && t.Input == mockInput-mockCached:
		input = "input excludes cache reads"
	case t.Cache.Read == mockCached && t.Input == mockInput:
		input = "input as sent (uncached on Anthropic, cached included on OpenAI)"
	default:
		input = "unexpected counts"
	}
	return reasoning, input
}

func openRO(path string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+path+"?mode=ro")
}

// report prints the assistant rows of session_message and the verdicts.
func report(w io.Writer, path string) error {
	db, err := openRO(path)
	if err != nil {
		return err
	}
	defer db.Close()
	rows, err := db.Query("SELECT data FROM session_message WHERE type = 'assistant' ORDER BY time_created")
	if err != nil {
		return fmt.Errorf("session_message: %w", err)
	}
	defer rows.Close()
	fmt.Fprintf(w, "mock usage: input %d (%d cached), output %d (%d reasoning), anthropic cache write %d\n\n",
		mockInput, mockCached, mockOutput, mockReasoning, mockCacheW)
	fmt.Fprintf(w, "%-12s %-20s %6s %6s %9s %6s %6s  %s\n", "provider", "model", "input", "output", "reasoning", "c.read", "c.wr", "verdict")
	usage := 0
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return err
		}
		var r row
		if err := json.Unmarshal(data, &r); err != nil {
			return errors.New("an assistant row is not valid JSON")
		}
		if r.Tokens == nil {
			fmt.Fprintf(w, "%-12s %-20s %s\n", r.Model.ProviderID, r.Model.ID, "no tokens (finish "+strconv.Quote(r.Finish)+")")
			continue
		}
		usage++
		t := r.Tokens
		rv, iv := verdicts(r)
		fmt.Fprintf(w, "%-12s %-20s %6d %6d %9d %6d %6d  %s; %s\n", r.Model.ProviderID, r.Model.ID, t.Input, t.Output, t.Reasoning, t.Cache.Read, t.Cache.Write, rv, iv)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if usage == 0 {
		return errors.New("no assistant row with tokens: did OpenCode reach the mock?")
	}
	return nil
}

// dump writes a CREATE TABLE + INSERT script of the given tables, in the
// order given. The output holds whatever OpenCode stored (prompts, titles):
// replace content with canaries and anonymize paths before committing it.
func dump(w io.Writer, path string, tables []string) error {
	db, err := openRO(path)
	if err != nil {
		return err
	}
	defer db.Close()
	schema := map[string]string{}
	rows, err := db.Query("SELECT name, sql FROM sqlite_master WHERE type = 'table' AND sql IS NOT NULL")
	if err != nil {
		return err
	}
	for rows.Next() {
		var name, ddl string
		if err := rows.Scan(&name, &ddl); err != nil {
			rows.Close()
			return err
		}
		schema[name] = ddl
	}
	rows.Close()
	fmt.Fprintln(w, "-- SPDX-License-Identifier: GPL-3.0-only")
	fmt.Fprintln(w, "-- Raw dump by tools/opencodefixture: review, anonymize and replace content with canaries before committing.")
	for _, t := range tables {
		ddl, ok := schema[t]
		if !ok {
			return fmt.Errorf("table %q not found (have %v)", t, slices.Sorted(maps.Keys(schema)))
		}
		fmt.Fprintf(w, "%s;\n", oneLine(ddl))
		// t is a name read from sqlite_master, not user text.
		if err := dumpRows(w, db, t); err != nil {
			return err
		}
	}
	return nil
}

// oneLine joins a multi-line CREATE statement and drops its constraints-only
// formatting whitespace.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func dumpRows(w io.Writer, db *sql.DB, table string) error {
	rows, err := db.Query(`SELECT * FROM "` + table + `" ORDER BY rowid`)
	if err != nil {
		return err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return err
	}
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		out := make([]string, len(vals))
		for i, v := range vals {
			out[i] = literal(v)
		}
		fmt.Fprintf(w, "INSERT INTO %s VALUES (%s);\n", table, strings.Join(out, ", "))
	}
	return rows.Err()
}

// literal renders one SQLite value as a SQL literal.
func literal(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case []byte:
		return fmt.Sprintf("X'%X'", x)
	case string:
		return "'" + strings.ReplaceAll(x, "'", "''") + "'"
	case time.Time:
		return "'" + x.UTC().Format(time.RFC3339Nano) + "'"
	}
	return "'" + strings.ReplaceAll(fmt.Sprint(v), "'", "''") + "'"
}
