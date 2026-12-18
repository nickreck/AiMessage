// Package status is the app's own model of a session's status and of a pull
// request's state. It is a pair of small state machines that know nothing about
// any particular agent, code host or transport. Each platform has an adapter,
// next to the code that talks to it, that turns its raw signals into the neutral
// events defined here. The machines decide the state; nothing else writes it.
package status
