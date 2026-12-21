// Package lobbies holds the lobbies: who sits where, and the game they play. The
// contract with the client is in docs/PROTOCOL.md.
//
// Locking: one mutex guards everything in a Lobby, and another the Manager's map
// of lobbies. The two are never held together. The lock of the random source
// comes last: nothing else is locked while it is held.
//
// Time: a Lobby has at most one timer, for whatever is due next. Every change
// raises the version and restarts the timer, and a timer that fires for an older
// version does nothing.
//
// Lobby.View is the only way out for a rack, and it gives a seat only its own.
package lobbies
