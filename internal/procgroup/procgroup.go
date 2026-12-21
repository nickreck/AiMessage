// Package procgroup starts child processes in their own group and ends the
// whole group, so the tools an agent started go with it. On Unix that is a
// process group and signals; on Windows, a new process group and taskkill /T.
package procgroup
