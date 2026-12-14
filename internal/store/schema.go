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
}
