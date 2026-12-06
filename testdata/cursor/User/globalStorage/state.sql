-- SPDX-License-Identifier: GPL-3.0-only
-- Cursor state.vscdb layout observed on 3.32.25 (composerData _v 18). Built into state.vscdb by the tests.
CREATE TABLE ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB);
INSERT INTO ItemTable VALUES ('cursorAuth/accessToken', 'SEETOK_CANARY_49');
INSERT INTO ItemTable VALUES ('secret://{"extensionId":"x"}', 'SEETOK_CANARY_50');
CREATE TABLE cursorDiskKV (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB);
INSERT INTO cursorDiskKV VALUES ('composerData:c1', '{"_v":18,"composerId":"c1","createdAt":1794038400000,"lastUpdatedAt":1794042000000,"modelConfig":{"modelName":"claude-4.5-sonnet","maxMode":false,"selectedModels":[{"modelId":"claude-4.5-sonnet"}]},"contextTokensUsed":12345,"contextTokenLimit":200000,"unifiedMode":"agent","text":"SEETOK_CANARY_40","richText":"SEETOK_CANARY_41","name":"SEETOK_CANARY_42","subtitle":"SEETOK_CANARY_43","conversationState":"SEETOK_CANARY_44","usageData":{}}');
INSERT INTO cursorDiskKV VALUES ('bubbleId:c1:b1', '{"_v":3,"bubbleId":"b1","type":1,"createdAt":"2026-11-07T08:00:01.000Z","text":"SEETOK_CANARY_45","richText":"SEETOK_CANARY_46","tokenCount":{"inputTokens":0,"outputTokens":0}}');
INSERT INTO cursorDiskKV VALUES ('bubbleId:c1:b2', '{"_v":3,"bubbleId":"b2","type":2,"createdAt":"2026-11-07T08:00:10.000Z","text":"SEETOK_CANARY_47","tokenCount":{"inputTokens":0,"outputTokens":0},"requestId":"r2"}');
INSERT INTO cursorDiskKV VALUES ('bubbleId:c1:b3', '{"_v":3,"bubbleId":"b3","type":2,"createdAt":"2026-11-07T08:05:00.000Z","text":"SEETOK_CANARY_48","tokenCount":{"inputTokens":100,"outputTokens":50},"requestId":"r3"}');
INSERT INTO cursorDiskKV VALUES ('bubbleId:c1:bad', '{"type":2,');
INSERT INTO cursorDiskKV VALUES ('checkpointId:c1:x', 'SEETOK_CANARY_51');
CREATE TABLE composerHeaders (composerId TEXT, workspaceId TEXT, createdAt INTEGER, lastUpdatedAt INTEGER, isArchived INTEGER, isSubagent INTEGER, recency INTEGER, checkpointAt INTEGER, subagentTypeName TEXT, value TEXT);
INSERT INTO composerHeaders VALUES ('c1', 'ws1', 1794038400000, 1794042000000, 0, 0, 0, 0, '', '{"name":"SEETOK_CANARY_52"}');
CREATE TABLE remoteAgentHeaders (id TEXT, value TEXT);
