// Package game holds the tiles, the melds and the game itself. The rules are in
// docs/RULES.md.
//
// A Game is a plain state machine: it does no I/O, reads no clock and takes no
// locks. The caller must serialize access to it.
package game
