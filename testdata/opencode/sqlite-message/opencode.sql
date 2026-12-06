-- SPDX-License-Identifier: GPL-3.0-only
-- OpenCode 1.x layout: table message(id, session_id, data). Built into opencode.db by the tests.
CREATE TABLE session (id TEXT PRIMARY KEY, title TEXT, directory TEXT);
INSERT INTO session VALUES ('ses_1', '"SEETOK_CANARY_33"', '/home/user/project-3');
CREATE TABLE message (id TEXT PRIMARY KEY, session_id TEXT NOT NULL, time_created INTEGER, time_updated INTEGER, data TEXT NOT NULL);
INSERT INTO message VALUES ('msg_1', 'ses_1', 1793786400000, 1793786400000, '{"id":"msg_1","sessionID":"ses_1","role":"assistant","time":{"created":1793786400000,"completed":1793786405000},"modelID":"gpt-5.4","providerID":"openai","cost":0.0123,"tokens":{"input":1000,"output":200,"reasoning":50,"cache":{"read":300,"write":0}},"path":{"cwd":"/home/user/project-3","root":"/home/user/project-3"},"system":["SEETOK_CANARY_30"],"summary":{"title":"SEETOK_CANARY_31"}}');
INSERT INTO message VALUES ('msg_u', 'ses_1', 1793786340000, 1793786340000, '{"id":"msg_u","sessionID":"ses_1","role":"user","time":{"created":1793786340000},"content":"SEETOK_CANARY_32"}');
INSERT INTO message VALUES ('msg_o', 'ses_1', 1793790000000, 1793790000000, '{"id":"msg_o","sessionID":"ses_1","role":"assistant","time":{"created":1793790000000},"modelID":"llama3","providerID":"ollama","tokens":{"input":5,"output":5,"cache":{"read":0,"write":0}}}');
CREATE TABLE part (id TEXT PRIMARY KEY, message_id TEXT, data TEXT);
INSERT INTO part VALUES ('prt_1', 'msg_1', '{"type":"text","text":"SEETOK_CANARY_34"}');
