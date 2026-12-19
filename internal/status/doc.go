// Package status is the app's own model of a session's status: a small state
// machine that knows nothing about any particular agent or transport. Each
// platform has an adapter, next to the code that talks to it, that turns its raw
// signals into the neutral events defined here. The machine decides the state;
// nothing else writes it.
package status
