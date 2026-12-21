# Rummi Q rules

Rummi Q is an original tile rummy game for 2 to 4 players. This file is the single source for the rules. The server enforces them; the client mirrors them only to give instant feedback.

## Tiles
- 106 tiles: numbers 1 to 13 in four colours (red, blue, black, purple), two copies of each, plus 2 jokers.
- Tile ids: colour letter (`r`, `b`, `k`, `p`), two-digit number, copy letter (`a` or `b`). Examples: `r07a`, `k13b`. Jokers are `j1` and `j2`.
- The id says everything about a tile. No other tile data is sent.

## Melds
A meld is an ordered list of 3 or more tiles. It is valid if it is a run or a group.
- **Run:** 3 to 13 tiles of one colour with consecutive numbers, in ascending order as listed. 1 is always low: `12 13 1` is not a run.
- **Group:** 3 or 4 tiles with the same number, all in different colours.
- **Jokers** stand for any tile. In a run, a joker takes the number its position implies, and that number must be within 1 to 13 (`joker 1 2` is invalid). In a group, a joker takes a colour that is not there yet, so a group never has more than 4 tiles.
- **Value of a meld:** the sum of the numbers its tiles stand for. A joker counts as the number it stands for. If the tiles are valid both as a run and as a group, use the higher value.

## Start
- Shuffle. Each player gets 14 tiles in their rack. The rest is the pool. The table is empty.
- A random seat starts. Turns go by seat number, ascending, then back to the lowest.

## A turn
The player does exactly one of:
1. **Play.** Put one or more rack tiles on the table. They may also rearrange the table freely. At the end:
   - every meld on the table is valid;
   - every tile that was on the table is still on the table (jokers included);
   - every other tile on the table came from the player's own rack;
   - at least one rack tile was played.
2. **Draw.** Take one tile from the pool. If the pool is empty, this is a pass.

**Initial meld.** Until a player has melded, a play must leave every existing meld exactly as it was (same tiles, same order; the order of melds on the table doesn't matter), and the new melds must be worth 30 or more in total. After such a play the player has melded, for the rest of the game.

## End
- A player who empties their rack wins at once.
- If the pool is empty and every player passes in a row, the game ends. The lowest rack sum wins; a tie goes to fewer tiles, then to the lower seat.
- **Scores:** each loser scores minus the sum of their rack (a joker counts 30). The winner scores the total of the losers' sums, as a positive number.

## Timer
If the lobby has a turn time and it runs out, the server draws for the player (or passes when the pool is empty). A half-finished rearrangement is never applied.
