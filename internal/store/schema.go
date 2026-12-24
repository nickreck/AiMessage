package store

// migrations are applied in order. Each entry is one version, numbered by its
// position, so only ever append: inserting or reordering entries renumbers
// every later one and breaks existing databases (see TestMigrationsAppendOnly).
var migrations = []string{
	`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	 CREATE TABLE kv (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	 CREATE TABLE sessions (
	   id TEXT PRIMARY KEY,
	   name TEXT NOT NULL,
	   repo TEXT NOT NULL DEFAULT '',
	   repo_path TEXT NOT NULL DEFAULT '',
	   branch TEXT NOT NULL DEFAULT '',
	   base_branch TEXT NOT NULL DEFAULT '',
	   tool TEXT NOT NULL DEFAULT '',
	   model TEXT NOT NULL DEFAULT '',
	   provider_session TEXT NOT NULL DEFAULT '',
	   worktree TEXT NOT NULL DEFAULT '',
	   prompt TEXT NOT NULL DEFAULT '',
	   status TEXT NOT NULL,
	   activity TEXT NOT NULL DEFAULT '',
	   started_at INTEGER NOT NULL,
	   state_at INTEGER NOT NULL,
	   exit_code INTEGER,
	   closed INTEGER NOT NULL DEFAULT 0,
	   pr_number INTEGER NOT NULL DEFAULT 0,
	   pr_url TEXT NOT NULL DEFAULT '',
	   pr_state TEXT NOT NULL DEFAULT '',
	   pr_base TEXT NOT NULL DEFAULT '',
	   pr_head TEXT NOT NULL DEFAULT '',
	   fallback_model TEXT NOT NULL DEFAULT '',
	   hook_state TEXT NOT NULL DEFAULT '',
	   status_source TEXT NOT NULL DEFAULT ''
	 );
	 CREATE TABLE activity (
	   bucket INTEGER NOT NULL,
	   session_id TEXT NOT NULL DEFAULT '',
	   repo TEXT NOT NULL DEFAULT '',
	   tool TEXT NOT NULL DEFAULT '',
	   typed_sec INTEGER NOT NULL DEFAULT 0,
	   viewed_sec INTEGER NOT NULL DEFAULT 0,
	   agent_sec INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (bucket, session_id)
	 );
	 CREATE TABLE meetings (
	   id TEXT PRIMARY KEY,
	   title TEXT NOT NULL DEFAULT '',
	   start_at INTEGER NOT NULL,
	   end_at INTEGER NOT NULL,
	   repo TEXT NOT NULL DEFAULT ''
	 );
	 CREATE TABLE shell_history (
	   id INTEGER PRIMARY KEY,
	   line TEXT NOT NULL,
	   at INTEGER NOT NULL
	 );
	 CREATE TABLE todos (
	   id TEXT PRIMARY KEY,
	   repo TEXT NOT NULL DEFAULT '',
	   title TEXT NOT NULL,
	   notes TEXT NOT NULL DEFAULT '',
	   done INTEGER NOT NULL DEFAULT 0,
	   created_at INTEGER NOT NULL
	 );
	 CREATE TABLE prompts (
	   id TEXT PRIMARY KEY,
	   title TEXT NOT NULL DEFAULT '',
	   body TEXT NOT NULL,
	   created_at INTEGER NOT NULL
	 );
	 CREATE TABLE usage_events (
	   id INTEGER PRIMARY KEY,
	   session_id TEXT NOT NULL DEFAULT '',
	   tool TEXT NOT NULL DEFAULT '',
	   model TEXT NOT NULL DEFAULT '',
	   input_tokens INTEGER,
	   output_tokens INTEGER,
	   cached_tokens INTEGER,
	   cost_micros INTEGER,
	   classification TEXT NOT NULL,
	   pricing_version TEXT NOT NULL DEFAULT '',
	   source TEXT NOT NULL DEFAULT '',
	   dedupe_key TEXT NOT NULL UNIQUE,
	   at INTEGER NOT NULL
	 );`,
	`ALTER TABLE sessions ADD COLUMN effort TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE sessions ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE sessions ADD COLUMN last_prompt_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE todos ADD COLUMN prompt TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE todos ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE todos ADD COLUMN session_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE todos ADD COLUMN done_at INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE todos ADD COLUMN tags TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE session_prs (
	   session_id TEXT NOT NULL,
	   number INTEGER NOT NULL,
	   url TEXT NOT NULL DEFAULT '',
	   title TEXT NOT NULL DEFAULT '',
	   state TEXT NOT NULL DEFAULT '',
	   base TEXT NOT NULL DEFAULT '',
	   head TEXT NOT NULL DEFAULT '',
	   draft INTEGER NOT NULL DEFAULT 0,
	   review TEXT NOT NULL DEFAULT '',
	   ci_state TEXT NOT NULL DEFAULT '',
	   checks TEXT NOT NULL DEFAULT '[]',
	   updated_at INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (session_id, number)
	 );
	 CREATE TABLE pr_comments (
	   session_id TEXT NOT NULL,
	   pr_number INTEGER NOT NULL,
	   id TEXT NOT NULL,
	   author TEXT NOT NULL DEFAULT '',
	   kind TEXT NOT NULL DEFAULT '',
	   body TEXT NOT NULL DEFAULT '',
	   path TEXT NOT NULL DEFAULT '',
	   url TEXT NOT NULL DEFAULT '',
	   at INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (session_id, pr_number, id)
	 );
	 CREATE TABLE session_commits (
	   session_id TEXT NOT NULL,
	   sha TEXT NOT NULL,
	   subject TEXT NOT NULL DEFAULT '',
	   author TEXT NOT NULL DEFAULT '',
	   at INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (session_id, sha)
	 );`,
	// 1.6.0 inserted the next three above session_prs instead of appending
	// them, which shifted every later version and broke upgrades from 1.5.x.
	// They live here now; repairIssueSync in store.go fixes databases that
	// 1.6.0 left half-migrated.
	`ALTER TABLE todos ADD COLUMN issue_number INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE todos ADD COLUMN issue_url TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE todos ADD COLUMN issue_state TEXT NOT NULL DEFAULT ''`,
	`CREATE TABLE IF NOT EXISTS dismissed_issues (
	   repo TEXT NOT NULL,
	   number INTEGER NOT NULL,
	   PRIMARY KEY (repo, number)
	 )`,
	// Claude Code writes one transcript line per content block and repeats the
	// message's usage on each, so earlier ingests counted a message once per
	// block. Keep the first row of each identical usage record.
	`DELETE FROM usage_events WHERE source = 'claude-jsonl' AND id NOT IN (
	   SELECT MIN(id) FROM usage_events WHERE source = 'claude-jsonl'
	   GROUP BY session_id, model, input_tokens, output_tokens, cached_tokens);
	 CREATE TABLE facts (
	   file TEXT NOT NULL,
	   bucket INTEGER NOT NULL,
	   session_id TEXT NOT NULL,
	   model TEXT NOT NULL DEFAULT '',
	   kind TEXT NOT NULL DEFAULT '',
	   sub INTEGER NOT NULL DEFAULT 0,
	   effort TEXT NOT NULL DEFAULT '',
	   source TEXT NOT NULL DEFAULT '',
	   repo TEXT NOT NULL DEFAULT '',
	   branch TEXT NOT NULL DEFAULT '',
	   tool TEXT NOT NULL DEFAULT '',
	   tier TEXT NOT NULL DEFAULT '',
	   entrypoint TEXT NOT NULL DEFAULT '',
	   perm_mode TEXT NOT NULL DEFAULT '',
	   messages INTEGER NOT NULL DEFAULT 0,
	   input_tokens INTEGER NOT NULL DEFAULT 0,
	   output_tokens INTEGER NOT NULL DEFAULT 0,
	   cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	   cache_write_tokens INTEGER NOT NULL DEFAULT 0,
	   cache_write_1h_tokens INTEGER NOT NULL DEFAULT 0,
	   thinking_tokens INTEGER NOT NULL DEFAULT 0,
	   thinking_ms INTEGER NOT NULL DEFAULT 0,
	   web_searches INTEGER NOT NULL DEFAULT 0,
	   web_fetches INTEGER NOT NULL DEFAULT 0,
	   prompts INTEGER NOT NULL DEFAULT 0,
	   prompt_chars INTEGER NOT NULL DEFAULT 0,
	   tool_calls INTEGER NOT NULL DEFAULT 0,
	   tool_errors INTEGER NOT NULL DEFAULT 0,
	   tool_denied INTEGER NOT NULL DEFAULT 0,
	   api_errors INTEGER NOT NULL DEFAULT 0,
	   turns INTEGER NOT NULL DEFAULT 0,
	   turn_ms INTEGER NOT NULL DEFAULT 0,
	   compactions INTEGER NOT NULL DEFAULT 0,
	   lines_added INTEGER NOT NULL DEFAULT 0,
	   lines_removed INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (file, bucket, session_id, model, kind, sub, effort)
	 );
	 CREATE INDEX facts_bucket ON facts(bucket);
	 CREATE TABLE cost_snapshots (
	   session_id TEXT NOT NULL,
	   start_time INTEGER NOT NULL,
	   model TEXT NOT NULL,
	   input_tokens INTEGER NOT NULL DEFAULT 0,
	   output_tokens INTEGER NOT NULL DEFAULT 0,
	   cache_read_tokens INTEGER NOT NULL DEFAULT 0,
	   cache_5m_tokens INTEGER NOT NULL DEFAULT 0,
	   cache_1h_tokens INTEGER NOT NULL DEFAULT 0,
	   cost_usd REAL NOT NULL DEFAULT 0,
	   PRIMARY KEY (session_id, start_time, model)
	 );
	 CREATE TABLE session_events (
	   id INTEGER PRIMARY KEY,
	   session_id TEXT NOT NULL,
	   at INTEGER NOT NULL,
	   kind TEXT NOT NULL,
	   from_value TEXT NOT NULL DEFAULT '',
	   to_value TEXT NOT NULL DEFAULT '',
	   detail TEXT NOT NULL DEFAULT ''
	 );
	 CREATE INDEX session_events_session ON session_events(session_id, at);
	 ALTER TABLE session_commits ADD COLUMN additions INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_commits ADD COLUMN deletions INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_commits ADD COLUMN files INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN merged_at INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN closed_at INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN additions INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN deletions INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN changed_files INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN commit_count INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE session_prs ADD COLUMN author TEXT NOT NULL DEFAULT '';
	 ALTER TABLE session_prs ADD COLUMN labels TEXT NOT NULL DEFAULT '';`,
	`CREATE TABLE memory_events (
	   id INTEGER PRIMARY KEY,
	   at INTEGER NOT NULL,
	   kind TEXT NOT NULL,
	   source TEXT NOT NULL,
	   event TEXT NOT NULL DEFAULT '',
	   session_id TEXT NOT NULL DEFAULT '',
	   repo TEXT NOT NULL DEFAULT '',
	   query TEXT NOT NULL DEFAULT '',
	   hits INTEGER NOT NULL DEFAULT 0,
	   ids TEXT NOT NULL DEFAULT '',
	   chars INTEGER NOT NULL DEFAULT 0
	 );
	 CREATE INDEX memory_events_at ON memory_events(at);`,
	// Usage detail: cache kinds priced separately, and how the figure was read.
	`ALTER TABLE usage_events ADD COLUMN cache_read_tokens INTEGER;
	 ALTER TABLE usage_events ADD COLUMN cache_5m_tokens INTEGER;
	 ALTER TABLE usage_events ADD COLUMN cache_1h_tokens INTEGER;
	 ALTER TABLE usage_events ADD COLUMN scope TEXT NOT NULL DEFAULT '';
	 ALTER TABLE usage_events ADD COLUMN method TEXT NOT NULL DEFAULT '';
	 ALTER TABLE usage_events ADD COLUMN plan TEXT NOT NULL DEFAULT '';
	 ALTER TABLE usage_events ADD COLUMN basis TEXT NOT NULL DEFAULT '';
	 ALTER TABLE usage_events ADD COLUMN tier TEXT NOT NULL DEFAULT '';`,
	// How a session is shown: its own terminal, or a conversation the app draws.
	`ALTER TABLE sessions ADD COLUMN mode TEXT NOT NULL DEFAULT ''`,
	// Whether Claude runs with its Chrome extension (--chrome).
	`ALTER TABLE sessions ADD COLUMN chrome INTEGER NOT NULL DEFAULT 0`,
	// Session role (quick, manager, worker), the work item it belongs to, and its policy (readonly).
	`ALTER TABLE sessions ADD COLUMN role TEXT NOT NULL DEFAULT '';
	 ALTER TABLE sessions ADD COLUMN work_id TEXT NOT NULL DEFAULT '';
	 ALTER TABLE sessions ADD COLUMN policy TEXT NOT NULL DEFAULT ''`,
	// Work items (structured work): the item, its versioned plans and its ledger of events.
	`CREATE TABLE work (
	   id TEXT PRIMARY KEY,
	   title TEXT NOT NULL DEFAULT '',
	   repo TEXT NOT NULL DEFAULT '',
	   base TEXT NOT NULL DEFAULT '',
	   objective TEXT NOT NULL DEFAULT '',
	   shape TEXT NOT NULL DEFAULT '',
	   autonomy INTEGER NOT NULL DEFAULT 3,
	   policy_json TEXT NOT NULL DEFAULT '',
	   phase TEXT NOT NULL DEFAULT 'planning',
	   paused INTEGER NOT NULL DEFAULT 0,
	   manager_session TEXT NOT NULL DEFAULT '',
	   worker_session TEXT NOT NULL DEFAULT '',
	   plan_version INTEGER NOT NULL DEFAULT 0,
	   approved_version INTEGER NOT NULL DEFAULT 0,
	   created_at INTEGER NOT NULL,
	   updated_at INTEGER NOT NULL,
	   closed INTEGER NOT NULL DEFAULT 0
	 );
	 CREATE TABLE work_plans (
	   work_id TEXT NOT NULL,
	   version INTEGER NOT NULL,
	   body TEXT NOT NULL DEFAULT '',
	   change_note TEXT NOT NULL DEFAULT '',
	   change_class TEXT NOT NULL DEFAULT '',
	   state TEXT NOT NULL,
	   created_at INTEGER NOT NULL,
	   PRIMARY KEY (work_id, version)
	 );
	 CREATE UNIQUE INDEX work_plans_one_proposed ON work_plans(work_id) WHERE state = 'proposed';
	 CREATE TABLE work_entries (
	   id INTEGER PRIMARY KEY AUTOINCREMENT,
	   work_id TEXT NOT NULL,
	   at INTEGER NOT NULL,
	   kind TEXT NOT NULL,
	   from_role TEXT NOT NULL DEFAULT '',
	   to_role TEXT NOT NULL DEFAULT '',
	   title TEXT NOT NULL DEFAULT '',
	   class TEXT NOT NULL DEFAULT '',
	   body TEXT NOT NULL DEFAULT '',
	   data TEXT NOT NULL DEFAULT '',
	   reply_to INTEGER NOT NULL DEFAULT 0,
	   delivered_at INTEGER,
	   resolved_at INTEGER,
	   idem_key TEXT UNIQUE
	 );
	 CREATE INDEX work_entries_work ON work_entries(work_id, id);`,
	// Work hardening: an optional per-work cost cap (micro-dollars, 0 = use the config default) and
	// the loop guard's persisted state (JSON), so restarts neither lose nor double count rounds.
	`ALTER TABLE work ADD COLUMN cost_cap_micros INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work ADD COLUMN loop_state TEXT NOT NULL DEFAULT '';`,
	`ALTER TABLE todos ADD COLUMN work_id TEXT NOT NULL DEFAULT ''`,
	// The plan graph (v2): one graph per plan version as the planner submitted it, and one row per
	// piece with its grade, routing (model, effort, estimate) and status.
	`CREATE TABLE work_graphs (
	   work_id TEXT NOT NULL,
	   version INTEGER NOT NULL,
	   graph_json TEXT NOT NULL,
	   plan_grade INTEGER NOT NULL DEFAULT 0,
	   created_at INTEGER NOT NULL,
	   PRIMARY KEY (work_id, version)
	 );
	 CREATE TABLE work_pieces (
	   work_id TEXT NOT NULL,
	   id TEXT NOT NULL,
	   version INTEGER NOT NULL,
	   kind TEXT NOT NULL DEFAULT '',
	   grade INTEGER NOT NULL DEFAULT 0,
	   tier INTEGER NOT NULL DEFAULT 0,
	   model TEXT NOT NULL DEFAULT '',
	   effort TEXT NOT NULL DEFAULT '',
	   est_low_micros INTEGER NOT NULL DEFAULT 0,
	   est_high_micros INTEGER NOT NULL DEFAULT 0,
	   status TEXT NOT NULL DEFAULT 'planned',
	   blocked_reason TEXT NOT NULL DEFAULT '',
	   overridden INTEGER NOT NULL DEFAULT 0,
	   assignment_json TEXT NOT NULL DEFAULT '',
	   grade_json TEXT NOT NULL DEFAULT '',
	   PRIMARY KEY (work_id, version, id)
	 );`,
	// Piece lifecycle (v2 builders): the builder session, its branch and worktree, the counters that
	// drive escalation, the merge into the integration branch, and the work's integration branch.
	`ALTER TABLE work_pieces ADD COLUMN session_id TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work_pieces ADD COLUMN branch TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work_pieces ADD COLUMN worktree TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work_pieces ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN escalations INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN rejections INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN merge_attempts INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN accepted INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN merged_sha TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work_pieces ADD COLUMN started_at INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN finished_at INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN fail_reason TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work ADD COLUMN integration_branch TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work ADD COLUMN integration_worktree TEXT NOT NULL DEFAULT '';`,
	// Autonomy slider went from 5 to 9 positions: the old position n is now 2n-1, so each work item
	// keeps the same preset. The stored policy's level follows when it is a JSON object with one.
	`UPDATE work SET autonomy = autonomy * 2 - 1 WHERE autonomy BETWEEN 1 AND 5;
	 UPDATE work SET policy_json = json_set(policy_json, '$.level', json_extract(policy_json, '$.level') * 2 - 1)
	   WHERE CASE WHEN json_valid(policy_json) AND json_type(policy_json) = 'object'
	     THEN json_type(policy_json, '$.level') = 'integer' AND json_extract(policy_json, '$.level') BETWEEN 1 AND 5
	     ELSE 0 END`,
	// Review (v2): each piece has an independent reviewer session and a count of review rounds; the
	// work item has a reviewer of the whole integration branch.
	`ALTER TABLE work_pieces ADD COLUMN review_round INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work_pieces ADD COLUMN reviewer_session TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work ADD COLUMN integration_reviewer TEXT NOT NULL DEFAULT '';`,
	// Skills a session was given: a JSON array of skill library ids.
	`ALTER TABLE sessions ADD COLUMN skills TEXT NOT NULL DEFAULT ''`,
	// Rubrics (v2): the rubrics in force when a work item was created, so editing the settings never
	// changes a request that exists. Empty means the shipped rubrics.
	`ALTER TABLE work ADD COLUMN rubrics_json TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work ADD COLUMN rubrics_hash TEXT NOT NULL DEFAULT '';`,
	// Request type: the planner tags a request when it completes it (feature, fix, improvement,
	// maintenance, investigation); type_source is planner or guessed.
	`ALTER TABLE work ADD COLUMN type TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work ADD COLUMN type_source TEXT NOT NULL DEFAULT '';
	 ALTER TABLE work ADD COLUMN type_reason TEXT NOT NULL DEFAULT ''`, // A key the client chooses for creating a work item: creating twice with the same key (a retried
	// request) gives the one item. Empty means the client sent none; only non-empty keys are unique.
	`ALTER TABLE work ADD COLUMN client_key TEXT NOT NULL DEFAULT '';
	 CREATE UNIQUE INDEX work_client_key ON work(client_key) WHERE client_key != ''`, // Every reconcile reads a work item's entries of one kind (phases, piece starts, reviews, consults).
	`CREATE INDEX work_entries_kind ON work_entries(work_id, kind, id)`,
	// Per-job review strictness, set once when the item is created: how many send-backs after a
	// review and how many consults a piece gets before it moves to a stronger builder. 0 means the
	// work_review_rounds / work_consult_limit setting applies.
	`ALTER TABLE work ADD COLUMN review_rounds INTEGER NOT NULL DEFAULT 0;
	 ALTER TABLE work ADD COLUMN consult_limit INTEGER NOT NULL DEFAULT 0`,
	// Job analytics: one row per work tool call a job's agent makes (MCP), allowed or refused. The
	// arguments are not kept, only their JSON size; at is unix ms.
	`CREATE TABLE work_tool_calls (
		id INTEGER PRIMARY KEY,
		work_id TEXT NOT NULL,
		session_id TEXT NOT NULL DEFAULT '',
		role TEXT NOT NULL DEFAULT '',
		piece_id TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL,
		at INTEGER NOT NULL,
		duration_ms INTEGER NOT NULL DEFAULT 0,
		ok INTEGER NOT NULL,
		error TEXT NOT NULL DEFAULT '',
		args_bytes INTEGER NOT NULL DEFAULT 0,
		idem_key TEXT NOT NULL DEFAULT ''
	 );
	 CREATE INDEX work_tool_calls_work ON work_tool_calls(work_id, at);
	 CREATE INDEX work_tool_calls_at ON work_tool_calls(at)`,
	// Bugs found in a commission after it was delivered, and their audit trail: one bug_events row per
	// change. Times are unix ms; a NULL time, size or cost is not known. issue_number 0 is a bug the
	// owner described; a GitHub issue is attached to one bug only.
	`CREATE TABLE bugs (
	   id TEXT PRIMARY KEY,
	   work_id TEXT NOT NULL,
	   repo TEXT NOT NULL,
	   title TEXT NOT NULL DEFAULT '',
	   description TEXT NOT NULL DEFAULT '',
	   severity TEXT NOT NULL DEFAULT '',
	   severity_source TEXT NOT NULL DEFAULT '',
	   suggested_severity TEXT NOT NULL DEFAULT '',
	   source TEXT NOT NULL DEFAULT 'owner',
	   issue_number INTEGER NOT NULL DEFAULT 0,
	   issue_url TEXT NOT NULL DEFAULT '',
	   found_at INTEGER NOT NULL,
	   feature_merged_at INTEGER,
	   feature_pr_number INTEGER NOT NULL DEFAULT 0,
	   feature_pr_url TEXT NOT NULL DEFAULT '',
	   feature_changed_lines INTEGER,
	   feature_cost_micros INTEGER,
	   triage_kind TEXT NOT NULL DEFAULT '',
	   triage_reason TEXT NOT NULL DEFAULT '',
	   triage_model TEXT NOT NULL DEFAULT '',
	   triage_failed INTEGER NOT NULL DEFAULT 0,
	   fix_kind TEXT NOT NULL DEFAULT '',
	   fix_session_id TEXT NOT NULL DEFAULT '',
	   fix_work_id TEXT NOT NULL DEFAULT '',
	   status TEXT NOT NULL DEFAULT 'open',
	   duplicate_of TEXT NOT NULL DEFAULT '',
	   reopen_count INTEGER NOT NULL DEFAULT 0,
	   fixing_at INTEGER,
	   fixed_at INTEGER,
	   closed_at INTEGER,
	   fix_pr_number INTEGER NOT NULL DEFAULT 0,
	   fix_pr_url TEXT NOT NULL DEFAULT '',
	   created_at INTEGER NOT NULL,
	   updated_at INTEGER NOT NULL
	 );
	 CREATE INDEX bugs_work ON bugs(work_id);
	 CREATE INDEX bugs_status ON bugs(status);
	 CREATE INDEX bugs_fix_session ON bugs(fix_session_id) WHERE fix_session_id != '';
	 CREATE INDEX bugs_fix_work ON bugs(fix_work_id) WHERE fix_work_id != '';
	 CREATE UNIQUE INDEX bugs_issue ON bugs(repo, issue_number) WHERE issue_number > 0;
	 CREATE TABLE bug_events (
	   id INTEGER PRIMARY KEY,
	   bug_id TEXT NOT NULL,
	   at INTEGER NOT NULL,
	   kind TEXT NOT NULL,
	   from_status TEXT NOT NULL DEFAULT '',
	   to_status TEXT NOT NULL DEFAULT '',
	   data TEXT NOT NULL DEFAULT ''
	 );
	 CREATE INDEX bug_events_bug ON bug_events(bug_id, id)`,
	// A bug filed on its own (the start bar's Attach bug): the errand it was found in (when the cheap
	// model linked it to one rather than a commission), and how linking went: '' for a bug filed in a
	// commission, else pending, linked, none (nothing fitted) or failed, with the model's reason and
	// which model it was.
	`ALTER TABLE bugs ADD COLUMN session_id TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN link_state TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN link_reason TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN link_model TEXT NOT NULL DEFAULT '';
	 CREATE INDEX bugs_session ON bugs(session_id) WHERE session_id != ''`,
	// Phones paired for remote access: the GitHub account each signed in with and the SHA-256 of
	// its device token (the token itself is never stored). A revoked device keeps its row.
	`CREATE TABLE remote_devices (
	   id TEXT PRIMARY KEY,
	   name TEXT NOT NULL,
	   github_login TEXT NOT NULL,
	   token_hash TEXT NOT NULL UNIQUE,
	   created_at INTEGER NOT NULL,
	   last_seen_at INTEGER,
	   revoked_at INTEGER
	 )`,
	// Remote access to paired phones is gone (the cloud replaced it), so its device table goes.
	// The entry above stays: migrations are numbered by position, so a database that ran it must
	// still skip it.
	`DROP TABLE IF EXISTS remote_devices`,
	// Cloud sync. cloud_records mirrors the synced repos' records as the cloud holds them (every
	// machine's, this one's too), keyed by repo slug; cloud_pushed is what this machine last pushed
	// of each of its own records: the version and the hash of the body, so a record is pushed again
	// only when it changed. The feed cursor and the machine id live in kv.
	`CREATE TABLE cloud_records (
	   repo TEXT NOT NULL,
	   kind TEXT NOT NULL,
	   id TEXT NOT NULL,
	   machine_id TEXT NOT NULL,
	   login TEXT NOT NULL,
	   version INTEGER NOT NULL,
	   deleted INTEGER NOT NULL DEFAULT 0,
	   seq INTEGER NOT NULL,
	   updated_at INTEGER NOT NULL,
	   body TEXT NOT NULL DEFAULT 'null',
	   PRIMARY KEY (repo, kind, id)
	 );
	 CREATE INDEX cloud_records_seq ON cloud_records(repo, seq);
	 CREATE TABLE cloud_pushed (
	   repo TEXT NOT NULL,
	   kind TEXT NOT NULL,
	   id TEXT NOT NULL,
	   version INTEGER NOT NULL,
	   hash TEXT NOT NULL,
	   deleted INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (repo, kind, id)
	 )`,
	// A private session is never sent to the cloud.
	`ALTER TABLE sessions ADD COLUMN private INTEGER NOT NULL DEFAULT 0`,
	// The owner's approvals of shared items that run code on this Mac (Python rubrics, skills that
	// start a command), each for one exact content, by its sha256.
	`CREATE TABLE cloud_approvals (
	   sha256 TEXT PRIMARY KEY,
	   approved_at INTEGER NOT NULL
	 )`,
	// What kind of bug it is, how far it reaches and where in the product it is, each with who set it
	// (haiku or owner) and triage's suggestion; '' until triage or the owner sets one.
	`ALTER TABLE bugs ADD COLUMN category TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN category_source TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN suggested_category TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN impact TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN impact_source TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN suggested_impact TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN area TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN area_source TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN suggested_area TEXT NOT NULL DEFAULT ''`,
	// A deployment bug's wait for its fix to deploy: the fix's merge commit, when it merged and when it
	// deployed (unix ms), the last deploy run seen with the fix, and how many such runs failed.
	`ALTER TABLE bugs ADD COLUMN deploy_sha TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN deploy_waiting_at INTEGER;
	 ALTER TABLE bugs ADD COLUMN deployed_at INTEGER;
	 ALTER TABLE bugs ADD COLUMN deploy_run_url TEXT NOT NULL DEFAULT '';
	 ALTER TABLE bugs ADD COLUMN deploy_failures INTEGER NOT NULL DEFAULT 0`,
	// Links between work items (commissions and errands): one builds on the other, or the two are
	// related. pair is the two ids sorted and joined with "|", so a pair links once whatever the kind
	// or direction.
	`CREATE TABLE IF NOT EXISTS item_links (
	   id TEXT PRIMARY KEY,
	   kind TEXT NOT NULL,
	   from_kind TEXT NOT NULL,
	   from_id TEXT NOT NULL,
	   to_kind TEXT NOT NULL,
	   to_id TEXT NOT NULL,
	   pair TEXT NOT NULL UNIQUE,
	   state TEXT NOT NULL,
	   source TEXT NOT NULL,
	   reason TEXT NOT NULL DEFAULT '',
	   model TEXT NOT NULL DEFAULT '',
	   created_at INTEGER NOT NULL,
	   confirmed_at INTEGER
	 );
	 CREATE INDEX IF NOT EXISTS item_links_from ON item_links(from_id);
	 CREATE INDEX IF NOT EXISTS item_links_to ON item_links(to_id)`,
	// The program running a grok session: '' for Grok Build, 'cursor-agent' for the fallback used
	// while Grok Build refuses the account.
	`ALTER TABLE sessions ADD COLUMN agent_cli TEXT NOT NULL DEFAULT ''`,
	// A work item's sessions, open first and newest first (SessionsOfWork), read for every synced
	// commission on each cloud sync pass.
	`CREATE INDEX IF NOT EXISTS sessions_work_id ON sessions(work_id, closed, started_at DESC)`,
	// Usage read by session (a commission's cost, the session list) or by time (the month's budget,
	// the latest session), a consult's answer found from the consult (polled while a builder waits;
	// the queries repeat the reply_to != 0 term so the partial index applies), and a role's
	// undelivered messages.
	`CREATE INDEX IF NOT EXISTS usage_events_session_at ON usage_events(session_id, at);
	 CREATE INDEX IF NOT EXISTS usage_events_at ON usage_events(at);
	 CREATE INDEX IF NOT EXISTS work_entries_reply ON work_entries(reply_to, kind) WHERE reply_to != 0;
	 CREATE INDEX IF NOT EXISTS work_entries_undelivered ON work_entries(work_id, to_role) WHERE delivered_at IS NULL`,
	// A commission's projects besides its primary one: a JSON array of WorkRepo, '' for none.
	`ALTER TABLE work ADD COLUMN extra_repos TEXT NOT NULL DEFAULT ''`,
	// A session's worktrees in projects besides its primary one: a JSON array of SessionWorktree,
	// '' for none.
	`ALTER TABLE sessions ADD COLUMN extra_worktrees TEXT NOT NULL DEFAULT ''`,
	// The project a piece changes: '' for the commission's primary one.
	`ALTER TABLE work_pieces ADD COLUMN repo TEXT NOT NULL DEFAULT ''`,
	// A session's pull requests and their comments are keyed by repository too (the lower-cased
	// owner/name of the pull request's URL), so two projects' pull requests with the same number
	// are both kept. Existing rows get the repository of their URL as PRRepo reads it (the URL is
	// copied into repo, then cut down to owner/name), or '' when it has none.
	`CREATE TABLE session_prs_by_repo (
	   session_id TEXT NOT NULL,
	   repo TEXT NOT NULL DEFAULT '',
	   number INTEGER NOT NULL,
	   url TEXT NOT NULL DEFAULT '',
	   title TEXT NOT NULL DEFAULT '',
	   state TEXT NOT NULL DEFAULT '',
	   base TEXT NOT NULL DEFAULT '',
	   head TEXT NOT NULL DEFAULT '',
	   draft INTEGER NOT NULL DEFAULT 0,
	   review TEXT NOT NULL DEFAULT '',
	   ci_state TEXT NOT NULL DEFAULT '',
	   checks TEXT NOT NULL DEFAULT '[]',
	   updated_at INTEGER NOT NULL DEFAULT 0,
	   created_at INTEGER NOT NULL DEFAULT 0,
	   merged_at INTEGER NOT NULL DEFAULT 0,
	   closed_at INTEGER NOT NULL DEFAULT 0,
	   additions INTEGER NOT NULL DEFAULT 0,
	   deletions INTEGER NOT NULL DEFAULT 0,
	   changed_files INTEGER NOT NULL DEFAULT 0,
	   commit_count INTEGER NOT NULL DEFAULT 0,
	   author TEXT NOT NULL DEFAULT '',
	   labels TEXT NOT NULL DEFAULT '',
	   PRIMARY KEY (session_id, repo, number)
	 );
	 INSERT INTO session_prs_by_repo(session_id, repo, number, url, title, state, base, head, draft, review, ci_state, checks,
	   updated_at, created_at, merged_at, closed_at, additions, deletions, changed_files, commit_count, author, labels)
	 SELECT session_id, url, number, url, title, state, base, head, draft, review, ci_state, checks,
	   updated_at, created_at, merged_at, closed_at, additions, deletions, changed_files, commit_count, author, labels
	 FROM session_prs;
	 UPDATE session_prs_by_repo SET repo = substr(repo, instr(repo, '://') + 3) WHERE instr(repo, '://') > 0;
	 UPDATE session_prs_by_repo SET repo = substr(repo, instr(repo, '/') + 1);
	 UPDATE session_prs_by_repo SET repo = CASE
	   WHEN instr(repo, '/pull/') > 1 AND instr(substr(repo, 1, instr(repo, '/pull/') - 1), '/') > 0
	   THEN lower(substr(repo, 1, instr(repo, '/pull/') - 1)) ELSE '' END;
	 CREATE TABLE pr_comments_by_repo (
	   session_id TEXT NOT NULL,
	   repo TEXT NOT NULL DEFAULT '',
	   pr_number INTEGER NOT NULL,
	   id TEXT NOT NULL,
	   author TEXT NOT NULL DEFAULT '',
	   kind TEXT NOT NULL DEFAULT '',
	   body TEXT NOT NULL DEFAULT '',
	   path TEXT NOT NULL DEFAULT '',
	   url TEXT NOT NULL DEFAULT '',
	   at INTEGER NOT NULL DEFAULT 0,
	   PRIMARY KEY (session_id, repo, pr_number, id)
	 );
	 INSERT INTO pr_comments_by_repo(session_id, repo, pr_number, id, author, kind, body, path, url, at)
	 SELECT c.session_id, COALESCE(p.repo, ''), c.pr_number, c.id, c.author, c.kind, c.body, c.path, c.url, c.at
	 FROM pr_comments c LEFT JOIN session_prs_by_repo p ON p.session_id = c.session_id AND p.number = c.pr_number;
	 DROP TABLE session_prs;
	 DROP TABLE pr_comments;
	 ALTER TABLE session_prs_by_repo RENAME TO session_prs;
	 ALTER TABLE pr_comments_by_repo RENAME TO pr_comments`,
}
