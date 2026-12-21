// Package lobbies holds the lobbies: who sits where, and the game they play. The
// contract with the client is in docs/PROTOCOL.md.
//
// Locking: one mutex guards everything in a Lobby, and another the Manager's map
// of lobbies. The two are never held together. The lock of the random source
// comes last: nothing else is locked while it is held.
//
// Time: a Lobby has at most one timer, for whatever is due next. Every change
// raises the version and restarts the timer, and a timer that fires for an older
// version does nothing. A lobby whose timer panics is removed.
//
// Limits: the Manager refuses a new lobby while there are too many live ones, in
// total or created by the same player.
//
// Bots: the timer also makes their moves, after a short time to think. A bot sees
// what a human in its seat would, and its move goes through the same checks.
//
// Results: the end of a game leaves a result per human in the Lobby. They go to
// the store later, without any lock and after the players know the new state.
//
// Lobby.View is the only way out for a human's rack, and it gives a seat only its
// own.
package lobbies
