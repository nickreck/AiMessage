# Test isolation

Every test builds what it needs and removes it afterwards. Check each new or changed test against this list.

- Files go in `t.TempDir()`. Environment (`HOME`, `PATH`, `GUILD_HOME`, anything else) goes through `t.Setenv()`. Anything a test starts (daemons, servers, child processes, databases, subscriptions) is stopped or closed in `t.Cleanup()`.
- Never touch the real `~/.guild`, `~/.claude` or `~/.grok`, and never the network. No file, port or socket is shared between tests.
- A package-level cache or variable a test can fill is reset at the start of every test that depends on it and again in cleanup. After changing `PATH` or binary paths, call `agents.ForgetCached()`.
- No dependence on test order, and no state left behind for the next test.
- Never wait with a fixed `time.Sleep`. Poll for the condition with a deadline of 15 seconds or more. A short wait is fine only to assert that something does not happen.
- Never read a log or state once right after an asynchronous change.
- No `t.Parallel()` in a test that sets environment variables or touches a process-wide resource.
- A test that fails under `-race -shuffle=on` is a bug in the test or the code, not something to retry or skip.

A test that proves nothing (asserts only that no error came back, or repeats the implementation) counts as missing.
