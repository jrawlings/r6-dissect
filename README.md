# r6-dissect (jrawlings fork)

Match replay parser, CLI and Go library for Rainbow Six Siege's Dissect (`.rec`) replay format.

Supports replays from **Y7S1 through Y11S3**.

This is a fork of [redraskal/r6-dissect](https://github.com/redraskal/r6-dissect) by way of
[ImAAhmad/r6-dissect](https://github.com/ImAAhmad/r6-dissect), with features and fixes ported from
[prestonwillis10/r6-dissect](https://github.com/prestonwillis10/r6-dissect). See
[What this fork adds](#what-this-fork-adds).

> **Work in progress.** The output format can still change. Fields marked *experimental* below are
> best-effort reverse engineering: use them, but check them before you rely on them.

## Contents

- [What it extracts](#what-it-extracts)
- [Install](#install)
- [CLI usage](#cli-usage)
- [Output reference](#output-reference)
- [Using it as a Go library](#using-it-as-a-go-library)
- [Map blueprints](#map-blueprints)
- [What this fork adds](#what-this-fork-adds)
- [Known limitations](#known-limitations)
- [Development](#development)
- [Credits](#credits)

## What it extracts

| Area | What you get |
| --- | --- |
| Match info | Game version, map, game mode, match type (Ranked, Quick Match, …), match ID, bomb site, teams, scores, round winner and how the round was won |
| Players | Username, Ubisoft profile ID, team, operator (after attacker swaps), spawn, **loadout** (primary, secondary, gadget, ability) with item **names** |
| Kill feed | Kills, deaths, downs (DBNO), revives, headshots, plant/disable start and complete, objective locates, operator swaps, BattlEye bans, disconnects |
| Timeline | Every event's **round phase** (Prep, Action, PostPlant) and **seconds since the action phase started**, so events order correctly across a plant |
| Weapons | The **weapon** behind every kill (asset ID and name) and which **loadout slot** it was in |
| Aim and stance | Where each player looks (yaw and pitch, about 5 times a second) and an estimate of their stance (Y11S3+) |
| Items | Which item each player holds (primary, secondary, gadget, ability, drone), every reload and every shot fired, on the round clock (Y11S3+) |
| Utility | Drones, thrown utility and placed devices with their path, a guessed owner and kind (Y11S3+) |
| Health | Every player's health through the round on the round clock (Y11S3+): each hit, down and heal |
| Stats | Per round and per match: score, kills, deaths, assists, downs, revives, headshots, headshot %, **damage taken**, **shots fired, gun hits and damage** (Y11S3+), 1vX clutches |
| Utility | Gadget deployments, drone and camera destructions, reinforcements, barricades *(experimental)* |
| Movement | Every player's position and facing through the round, **timestamped on the round clock** (Y11S3+) |
| Anti-cheat | Optional aim analysis per player (`--analyze`) *(experimental)* |
| Robustness | Unreadable packets become `warnings`, a round file that fails twice becomes `skippedRounds` (one retry first: a round can fail once and read fine the next time); the rest of the match still parses |
| Output | JSON for a round or a whole match, or an Excel workbook for a match |

## Install

There are no prebuilt releases for this fork yet. Build it with Go 1.24 or newer:

```bash
git clone https://github.com/jrawlings/r6-dissect
cd r6-dissect
go build -o r6-dissect .        # r6-dissect.exe on Windows
```

To build for Windows from another OS: `GOOS=windows GOARCH=amd64 go build -o r6-dissect.exe .`

To build without network access later, run `go mod vendor` once while online; `go build` then uses
the `vendor/` folder.

## CLI usage

Replays live in the game's `MatchReplay` folder, one folder per match
(`Match-<date>_<time>-<id>`) with one `.rec` file per round
(`…-R01.rec`, `…-R02.rec`, …).

```bash
# Print the header of a match or round (version, map, players, …)
r6-dissect --info Match-2026-11-28_14-21-05-31716
r6-dissect --info Match-2026-11-28_14-21-05-31716/Match-2026-11-28_14-21-05-31716-R01.rec

# A whole match to JSON (all rounds plus match totals)
r6-dissect Match-2026-11-28_14-21-05-31716 -o match.json

# A whole match to Excel (one sheet per round plus a match sheet)
r6-dissect Match-2026-11-28_14-21-05-31716 -o match.xlsx

# One round to JSON
r6-dissect Match-2026-11-28_14-21-05-31716/Match-2026-11-28_14-21-05-31716-R01.rec -o round.json

# Add the aim analysis to the JSON
r6-dissect Match-2026-11-28_14-21-05-31716 --analyze -o match.json

# Write JSON to stdout instead of a file
r6-dissect Match-2026-11-28_14-21-05-31716

# Pipe a round file in on stdin (JSON to stdout)
cat Match-2026-11-28_14-21-05-31716-R01.rec | r6-dissect
```

| Flag | Meaning |
| --- | --- |
| `-o, --output <path>` | Output file. The extension picks the format (`.json` or `.xlsx`) unless `--format` is given |
| `-f, --format json\|excel` | Output format. Excel needs a match folder |
| `--info` | Print the replay header only (fast) |
| `--analyze` | Add the per-player aim analysis to the JSON output |
| `-p, --dump` | Write the decompressed replay bytes, for reverse engineering |
| `-d, --debug` | Verbose logging to stderr |
| `-v, --version` | Print the version |

Exit behaviour for a match: if some round files can't be read, they are skipped, logged, and listed
under `skippedRounds`, and the command still succeeds. It fails only when no round can be read.

## Output reference

### Match JSON

```jsonc
{
  "rounds": [ /* one round object per readable round file, see below */ ],
  "stats": [ /* per-player match totals */ ],
  "result": { "score": [3, 1], "toWin": 4, "overtime": false, "winner": 0, "endedEarly": true },
  "skippedRounds": [ { "file": "…-R03.rec", "index": 2, "error": "…" } ],  // only when a round failed
  "analysis": { /* only with --analyze */ }
}
```

`result` is the final score by team index, from the last recorded round. `toWin` is the score needed
to win (4 in ranked; 5 once both teams reach 3 and it goes to overtime). `endedEarly` is true when
neither team reached `toWin`: the match ended before it was decided on rounds, usually a surrender,
or the replay is missing its last rounds. The replay doesn't record who ended it.

### Round JSON

A round is its header fields plus `matchFeedback`, `stats` and the event lists. Abbreviated, from a
real Y11S3 ranked round:

```jsonc
{
  "gameVersion": "Y11S3_Alpha04",
  "codeVersion": 10048442,
  "timestamp": "2026-11-28T14:22:10Z",
  "matchType": { "name": "Ranked", "id": 2 },
  "matchID": "07d4462d-2fcf-4daf-9f5d-30db4cff29c8",
  "map": { "name": "KafeDostoyevskyY10", "id": 413845419788 },
  "gamemode": { "name": "Bomb", "id": 327933806 },
  "site": "3F Bar, 3F Cocktail Lounge",
  "roundNumber": 0,
  "teams": [
    { "name": "YOUR TEAM", "startingScore": 0, "score": 0, "won": false, "role": "Attack" },
    { "name": "ENEMY TEAM", "startingScore": 0, "score": 1, "won": true, "winCondition": "KilledOpponents", "role": "Defense" }
  ],
  "players": [
    {
      "username": "jrawlings",
      "profileID": "f4864b45-…",
      "teamIndex": 0,
      "operator": { "name": "Brava", "id": 288200866821 },
      "spawn": "Park",
      "loadout": { "primary": 38581443640, "secondary": 139558931725, "gadget": 133651070240, "ability": 288200866756,
                   "primaryName": "PARA-308", "secondaryName": "Super Shorty", "gadgetName": "Claymore", "abilityName": "Kludge Drone" }
    }
  ],
  "matchFeedback": [
    { "type": { "name": "DBNO", "id": 11 }, "username": "ShelyBelly", "target": "mrkanttwist",
      "time": "2:39", "timeInSeconds": 159, "phase": "Action", "elapsedSeconds": 20 },
    { "type": { "name": "Kill", "id": 0 }, "username": "ShelyBelly", "target": "mrkanttwist", "headshot": false,
      "time": "2:34", "timeInSeconds": 154, "phase": "Action", "elapsedSeconds": 25,
      "dbnoBy": "ShelyBelly", "weaponID": 53995319912, "weaponName": "T-5 SMG", "weaponSlot": "primary" }
  ],
  "stats": [
    { "username": "jrawlings", "score": 290, "kills": 2, "dbnos": 0, "revives": 0, "died": true,
      "assists": 0, "headshots": 2, "headshotPercentage": 100, "damageTaken": 100 }
  ],
  "cameraDestructions": [ { "destroyedBy": "Tomiokaa_", "time": 20 } ],
  "droneDestructions": [ { "destroyedBy": "Kre8tive_Ninja", "time": 24 } ],
  "scans": [ { "team": "Attack", "t": -2.52, "players": 5 },
             { "team": "Defense", "t": 8.61, "players": 5, "afterTeammateDown": true } ],
  "gadgetDeployments": [ { "username": "hydro00", "operator": "Mute", "gadgetType": "Signal Disruptor", "time": 31 } ],
  "movements": [ { "entityId": 184, "objectId": 4027904273, "username": "sebas02diez", "team": "Defense",
                   "positions": [ { "x": -17.05, "y": 0.39, "z": 8.8, "yaw": 112.4, "t": -44.12 } ] } ],
  "warnings": [ /* only when a packet failed to parse */ ]
}
```

#### Header

| Field | Notes |
| --- | --- |
| `gameVersion`, `codeVersion` | Season build string and numeric build |
| `timestamp`, `matchID` | When the round was recorded; the match's ID (shared by all its rounds) |
| `matchType` | `Ranked`, `RankedSoloDuoOrFlex` (Y11S4+: every ranked match. The replay doesn't say whether it was Solo/Duo or Flex; the header of a Flex match is the same as a Solo/Duo one apart from IDs and times. R6 Tracker knows the queue, and its match IDs are the replay's `matchID`), `UnrankedY11` (Y11S3+ Unranked), `TeamDeathmatch` (Y11S3+), `ThreeVsThree` (Y11S4+ 3v3), `QuickMatch`, … Types this version can't name appear as `MatchType(<id>)` |
| `gamemode`, `map` | Names, or `GameMode(<id>)` / `Map(<id>)` for ones it can't name yet |
| `site` | The bomb site played. Absent in modes without sites |
| `roundNumber`, `overtimeRoundNumber`, `roundsPerMatch`, `roundsPerMatchOvertime` | Round counters (0-based) |
| `teams[]` | `name` (from the recording player's view), `startingScore`, `score`, `won`, `winCondition` (`KilledOpponents`, `DefusedBomb`, `DisabledDefuser`, `Time`), `role` (`Attack`/`Defense`). An abandoned or remade round (Y9S4+) has `won: false` on both teams and no `winCondition` |
| `recordingPlayerID`, `recordingProfileID` | Who recorded the replay |
| `gmSettings`, `playlistCategory`, `additionalTags` | Raw game-mode settings |

#### Players

| Field | Notes |
| --- | --- |
| `username`, `profileID`, `id` | Ubisoft name and IDs. Y11S4+ replays sometimes carry a blank name; that player is named `Hidden-<first 8 characters of profileID>`, and kill feed entries for them use that name when they are the only blank-named player in the round |
| `teamIndex` | Index into `teams` |
| `operator` | `{name, id}`; reflects attacker operator swaps during prep |
| `spawn` | Attacker spawn point, or the defended site for defenders |
| `loadout` | Y8S1+. `primary`, `secondary`, `gadget`, `ability` as game asset IDs at the end of prep, and `primaryName`, `secondaryName`, `gadgetName`, `abilityName` where the ID is known (about 200 items: every operator ability, all 14 secondary gadgets, nearly every gun). Since his rework Blackbeard's `primary` is the H.U.L.L. shield and his `secondary` is his rifle |
| `heroName`, `alliance`, `roleName`, `roleImage`, `rolePortrait` | Raw header values |

#### Kill feed (`matchFeedback`)

Event types: `Kill`, `Death`, `DBNO`, `Revive`, `DefuserPlantStart`, `DefuserPlantComplete`,
`DefuserDisableStart`, `DefuserDisableComplete`, `LocateObjective`, `OperatorSwap`, `Battleye`,
`PlayerLeave`, `Other`.

| Field | Notes |
| --- | --- |
| `type` | `{name, id}` |
| `username`, `target` | Actor and victim. For a `Death` with no killer, `username` is the player who died |
| `time`, `timeInSeconds` | The in-game timer as shown. It restarts each phase, so don't compare it across phases |
| `phase` | `Prep`, `Action` or `PostPlant` |
| `elapsedSeconds` | Seconds since the action phase started; negative in prep; keeps counting after a plant. Use this to order or compare events |
| `t` | `elapsedSeconds` to the hundredth of a second, from the packet's tick (Y11S3+). Use it for trade windows and refrags |
| `headshot` | Kills only |
| `weaponID`, `weaponName`, `weaponSlot` | Kills (and downs): the finishing item's asset ID and name, and the slot (`primary`, `secondary`, `gadget`, `ability`) it held in the killer's loadout. No slot means the item wasn't in that loadout, e.g. a deployed gadget |
| `dbnoBy`, `finishedBy`, `bleedOut` | Who downed the target, who finished them, and whether they bled out |
| `operator` | For `OperatorSwap` |
| `message` | For `Other` |

#### Stats

Round `stats[]`: `username`, `score`, `kills`, `died`, `assists`, `dbnos`, `revives`,
`headshots`, `headshotPercentage`, `damageTaken` (Y10S4+, HP lost from any source; boost-health decay
excluded), `shotsFired`, `gunHits`, `bulletsHit` and `gunDamage` (Y11S3+, see `shots[]` below), and for the last
player standing on the winning side `1vX` and `clutchDetail` (`opponentsAlive`, `timeStarted`,
`won`, `kills`).

Match `stats[]` sums the rounds: `rounds`, `kills`, `deaths`, `assists`, `dbnos`, `revives`,
`headshots`, `headshotPercentage`, `damageTaken`, `shotsFired`, `gunHits`, `bulletsHit`, `gunDamage`.

#### Utility *(experimental)* and movement

| Field | Notes |
| --- | --- |
| `gadgetDeployments[]` | `username`, `operator`, `gadgetType`, `time` |
| `droneDestructions[]` | `destroyedBy`, `time`: a defender's own +10 while holding a gun and aimed within 10° of an attacker drone's last known position (Y11S3+, see below) |
| `cameraDestructions[]` | `destroyedBy`, `time`, `objectId` (the camera in `cameras[]`): an attacker's own +10 while holding a gun and aimed within 3° of a built-in camera (Y11S3+, see below) |
| `cameras[]` | The map's built-in cameras (Y11S3+): `objectId`, `x`, `y`, `z`. IDs are stable from match to match on a map |
| `scans[]` | Team-wide +10s: `team`, `t`, `players`, `afterTeammateDown` (see below) |
| `reinforcements[]` | `username`, `time`. Y11S3+: a defender's own +10 followed within 3 s by drawing their gun again (reinforcing puts it away) |
| `barricades[]`, `utilityEvents[]` | When present in the replay |
| `locationEvents[]` | Room changes with `username`, `room`, `time`. Not present in Y11S3 replays |
| `movements[]` | Per player: `username`, `team`, `objectId` (the character's network object, Y11S3+), `entityId`, `positions[]`, `aim[]` and `stance[]` (see below), `idle` |

`time` in these lists is the raw in-game timer, not `elapsedSeconds`.

`scans[]`: the game gives a whole team +10 score at once, the dead included. Four or more teammates
getting +10 within a second is one entry; these are never counted as drone or camera kills (before,
each was counted as one drone kill per defender). On attack in prep it's an enemy scanned by a
drone. Most others come within a second of a teammate going down (`afterTeammateDown`), which is
not a scan; the rest, during the action phase, are most likely drone or camera scans. `t` is on the
same clock as `elapsedSeconds`.

A defender's own +10 (not part of a team-wide one) is a reinforcement when their gun comes out
again within 3 s, a drone kill when they held a gun and aimed within 10° (yaw and pitch) of a drone
from 1.5 s before to 0.5 s after it, and otherwise left out: it can be one of their gadgets going
off or taking fire while holding a gadget. Checked against moments confirmed in-game: 3
reinforcements, 2 drone kills, a Thorn trap and a C4 hit, all classified right. The drone
position is its last known one, so a drone moved since it was last seen can be missed.

Built-in cameras are fixed map objects sent once when the round file opens; their record has a
signature after the rotation (`01 00 80 00`, five varying bytes, six zero bytes, `82 42 00 00 01`)
that picks out 6 to 10 objects a map. An attacker's own +10 is a camera kill when they held a gun
and aimed within 3° of one, from 1.5 s before to 0.5 s after it. Checked against 3 camera kills
confirmed in-game (aim 0.4°, 0.6° and 1.1° off); defenders' own +10s, as a control, are that close to a
camera 5% of the time. An attacker's own +15 is their gadget being used or set off (3 confirmed
in-game), not a camera.

`heldItems[]` (Y11S3+): `t`, `username`, `slot` (`primary`, `secondary`, `gadget`, `ability`, `drone`)
and `itemID` (the asset ID, as in `loadout`), each time a player takes an item in hand. At kills the
held item is the kill weapon's slot 87% of the time; most misses are a switch in the same instant.

`reloads[]` (Y11S3+): `start`, `end`, `username`, `slot`. Reloads take a fixed time per weapon (a
tactical and a full reload); `end` is missing when the reload never finished.

`shots[]` (Y11S3+): `t`, `username`, `slot` (`primary` or `secondary`), `itemID` and `count`, read
from each weapon's magazine count, which drops by one per round fired. The replay writes the count
about 15 times a second, so a fast gun's shots can share an update (`count` 2); shot totals are
exact, times are to about 0.07 s. A magazine coming out on a reload (the count falls to the one
chambered round) is not a shot. Round stats count these as `shotsFired`; `gunHits` and
`gunDamage` are the player's gunfire hits on enemies in `healthEvents` and the HP they took. A burst
that lands within one update is one hit, so `gunHits / shotsFired` is a floor on accuracy, not
bullets hit per shot.

Each gunfire `healthEvents[]` entry with a shooter carries `bullets`, an estimate of the bullets in
that drop: the drop over 0.9 × the weapon's body damage, rounded (limb hits take about 0.75 of it).
The weapon is the one the shooter fired last, up to half a second before. A down or kill only shows
the HP that was left, so its estimate is a floor; a headshot kill is 1; pellet shotguns and guns
without a known damage count 1 per hit. `bulletsHit` sums these, so `bulletsHit / shotsFired`
estimates accuracy. In the archive's Y11S4 matches most drops are one bullet.

`gadgets[]` (Y11S3+): non-player objects that moved with a position: `objectId`, `kind`, `owner`,
`team`, `start`, `end` and a `path` of about two samples a second. `kind` is a guess: `drone` (long
and moving), `thrown` (a short arc) or `placed` (barely moves). `owner` is the player standing within
2 m when the object first appears, so drones launched in prep (before attackers' characters exist)
have no owner but `team: Attack`, and anything that appears away from its user has none. Records
that aren't positions (x exactly 0 with small y and z, or a unit vector, sent by objects sitting
still) are left out of the path.

`healthEvents[]` (Y11S3+): every health change as `t`, `username`, `kind` (`hit`, `down`, `revive`,
`heal`), `hp`, `change`. Downs carry `inFeed`, false for the downs the kill feed misses (ones that
were revived, and most team kills). Hits and downs carry `by`, `byFacing` and `byDistance`:

- For a down the kill feed records, `by` is the player the feed credits.
- Otherwise `by` is inferred from positions and facing: the enemy aimed at the player at that moment
  (within 15°, up to 60 m). A still player sends no position records, so their last facing holds,
  and downed players are skipped. On a sample of 63 rounds this names the feed's killer 72% of the
  time, someone else 10% and nobody 16%.
- Damage over time: a run of four or more equal hits of 10 HP or less, 0.15-0.6 s apart (Maestro's
  Evil Eye, gas, fire, a Gu mine), is marked `periodic: true` and gets no `by`: nobody was shooting.
- Team damage: when no enemy fits, or a teammate is aimed at least 5° more squarely, a teammate aimed
  at the player (within 10°, up to 40 m) is named and `byTeammate` is true. A teammate whose aim runs
  on past the player to an enemy is ignored, since they were shooting at the enemy. No teammate is
  named while a living enemy has had no position for 10 s (no character, Skopos's second body, a
  long still stretch): that enemy may be the shooter.
  When no enemy's body faces the player, an enemy whose camera aimed within 10° of them (3D, eye to
  body, within 0.3 s) is named: on downs the kill feed names, that picks the feed's killer 91% of
  the time. It named 44 more ranked hits; hits with no shooter went from 378 to 334, most of the
  rest small (10 HP or less), damage over time or explosions. Treat these as
  likely, not certain: on downs where the feed names an enemy, about 1 in 80 was wrongly put on a
  teammate.
  When neither a body nor a camera faced the victim at the hit, an enemy whose body faced them
  (within 15°) in a record from 0.5 s before to 0.3 s after it is named, with `byLateTurn: true`: a
  shooter swinging onto the victim as they fire can face them only between two records. This is a
  weaker guess: of those hits followed within 5 s by a down in the feed, the named player made the
  down 2 times in 3 (85% for other named hits). It named 71 more ranked hits (291 to 220 left).
  Before that guess, a hit within 0.1 s before to 0.4 s after a gadget ends (goes off) within 5 m
  of the victim goes to the gadget's owner, with `byGadget` (its `objectId`), when the gadget belongs
  to an operator whose own gadget hurts players (Thorn, Kapkan, Goyo, Tachanka, Kaid, Bandit, Ash,
  Zofia, Fuze, Capitão), once per gadget and player. It was checked on a Thorn trap confirmed
  in-game (20 damage, 4.3 m, 0.02 s after the trap's record ends) and names 4 ranked hits, all Thorn
  traps: other traps are often not tracked as gadgets, and a gadget's end next to a hit that a body
  or camera already explains is often a gadget shot during the fight. Grenades and charges anyone
  carries are not attributed (the owner is often unknown).
  Kapkan's traps are not tracked as gadgets. A trap hit an attacker for exactly 62 in a confirmed
  case (29 Nov 2026, a Nokk taking 62 and then the rest 0.1 s later), so an attacker's hit of exactly
  62 that no body or camera explains, in a round with a Kapkan on defense, goes to that Kapkan with
  `byTrap: "Kapkan"`. 62 is also a common gunshot, which is why a shooter facing the victim from
  within 10 m still comes first.

  Every hit and down also has a `cause`, worked out in this order (the kill feed's killer still
  overrides `by` on downs):

  | `cause` | Evidence | Ranked hits |
  |---|---|---|
  | `fire` | 3 or more drops of exactly 14 HP, 0.28–0.40 s apart (a fire's ticks). `by`: the Goyo, Tachanka or Capitão whose gadget is within 5 m, an enemy's first, else the player's own team's (`byTeammate`) | 73 (15 with `by`) |
  | `hazard fire` | a fire's ticks within 5 m of a map hazard that went off in the last 20 s (`byEffect`) | 11 |
  | `over time` | other damage over time (`periodic`: 4+ equal drops of 10 HP or less). `by`: an enemy Smoke, Lesion or Maestro gadget within 5 m | 40 (none with `by` yet) |
  | `gunfire` | a body or camera facing the player (`byLateTurn` for the weaker late-turn guess) | 4,016 |
  | `gadget` | a Thorn, Kapkan, Goyo... gadget ending within 5 m (`byGadget`) | 7 |
  | `trap` | a Kapkan trap's 62 (`byTrap`) | 7 |
  | `hazard` | the blast of a map hazard within 5 m, 0.7 s before to 0.1 s after its fire records begin (`byEffect`). `by`: the player whose gadget or trap hit the victim in the 0.3 s before, which set it off. Also a down the kill feed credits to weapon 70077334926, a gas pipe, with `by` the player it credits (who set it off) | 5 |
  | `explosive` | any thrown or placed gadget (a grenade, a charge) ending within 5 m, 0.1 s before to 0.4 s after the hit (`byGadget`, `by` its owner when known) | 10 |
  | `fall` | a drop of 2.5 m or more in the 1.5 s before, no enemy within 5 m | 5 |
  | `melee` | a down the kill feed credits to weapon 3099101909, the melee (always one hit: confirmed on kills at arm's length taking the player to 0) | 3 (6 in all modes) |

  A trap or hazard beats a shooter who faces the player from further than 10 m (on a confirmed
  case, a Kapkan trap hit a Nokk for 62 and set off a gas pipe that downed her 0.1 s later while
  the trap's owner happened to face her from 28 m). A gadget does not: many gadgets end when shot
  in the middle of a fight. About 200 ranked hits have no cause. Feed downs credited correctly by
  the inference alone are unchanged (98.5%).

`effects[]` (Y11S3+): fires and blasts the replay draws, each with `id`, `start` and `end` (round
clock), `x`, `y`, `z` and `size` (a counter that grows while it spreads, to about 20).
`hazard: true` when it sits within 1 m of a map object of the two kinds gas pipes are: a gas pipe or
similar map hazard going off. Confirmed on Consulate (two pipes on the first floor, one blown in
prep, one set off by a Kapkan trap). The same pipes report exactly the same spot every time.

`health[]` (Y11S3+): per player, `username` and `points[]` of `t` (round clock) and `hp`, one point
per change. A drop is a hit, 0 is downed or dead, a rise is a heal, revive or armor. Each player
starts with their spawn health: defenders at the start of prep, attackers just before the action
phase (t ≈ −0.7, or 0 when they ended the previous round unhurt and no reset was written). Fewer
than 1% of players have no points (their health component isn't linked); some downs show no 0.

Each `positions[]` sample has:

| Field | Notes |
| --- | --- |
| `x`, `y`, `z` | Map coordinates in metres; `z` is height (floors are about 3–4 m apart) |
| `t` | Round clock of the sample, same scale as `elapsedSeconds`: seconds since the action phase started, negative in prep. Y11S3+ |
| `yaw` | Direction the character faces in the x-y plane, in degrees: 0 faces +x, 90 faces +y. Y11S3+: on roughly half the samples (the game only sends rotation with some updates) |
| `pitch` | Older replays only; Y11S3 replays don't carry it |

`aim[]` (Y11S3+): `t`, `yaw` and `pitch` in degrees (pitch positive up), from the player's camera,
kept every 0.2 s while it moves. At ranked kills the killer's camera points at the victim within a
median 3° of yaw and 2° of pitch. The camera's direction sometimes swings down past vertical and
stays there, pointing at the floor behind the player while they keep facing (and shooting)
forward; those stretches are left out of `aim[]`, so it can have gaps of a few seconds. Gaps also
mean the camera didn't move. `stance[]`: `t` and `stance` (`stand`, `crouch`, `prone`) at each
change, judged from the camera's height above the feet (about 1.0–1.4 m standing, 0.5–0.85 m
crouched). The ranges overlap (the camera dips when sprinting), and nothing is sent while the
camera is still, so treat stance as an estimate. About 1 ranked player-round in 19 has no camera matched.

A player's camera can change ID during the round (often when the action phase starts). Each
character keeps the camera that best follows its feet, and other cameras that are near its feet
for at least half the positions that can be compared (a still player sends no feet positions),
and that no other character matches better, fill the gaps in its track. That raised the median
share of a ranked player-round covered by aim samples from 57% to 67% and raised the ranked kills
with an aim sample at the kill from 902 to 937, with the same accuracy (15% more than 30° off). Long gaps remain where no camera
of the player is found.

`idle` (Y11S3+): `true` when the player never moved more than 2 m from where they spawned and
never moved their camera, for at least 30 s: AFK or disconnected (a teammate who said his internet
dropped, killed on his spawn point in two ranked rounds, is the case it was checked on). Across the
archive it marks 3 ranked player-rounds and 3 in other modes. Such a player sends almost no
positions, so they also have no aim.

A character left with no camera (often a player who stood still a lot, so a camera can't follow
their feet on half of all its positions) takes the camera that is near its feet on at least half
the positions that can be compared, that no other character matches better, and whose look
direction stays within 30° of the body's facing on at least 70% of at least 20 samples (cameras
matched the first way: median 85%). A camera on the character's feet on at least two thirds of
those positions, matched best by that character, needs only 50%: the body's facing lags the camera,
and such cameras agree 60–66% of the time. That looser pass runs after the 70% one, so it never
takes a camera an earlier pass would have given. Ranked player-rounds with no aim went from 185 to
153 of 2,077 with the first rule, and to 140 by also skipping a camera that another character still
without one matches better.

A camera's records are not stored in time order (the state stream comes in several chains), so
they are sorted by tick before aim is thinned to one sample per step; read in file order, one late
record hid every earlier one. Sorting raised the median share of a ranked player-round covered by
aim from 70% to 75% and kills with an aim sample from 1,246 to 1,287, with accuracy at kills a
little better (15.9% more than 30° off, from 16.3%).

Some of a camera's records hold a small counter (0, 1, 2…) and two values between −1 and 1 instead
of a position or a direction; their first word reads as a zero float. In some rounds they outnumber
the real positions, so a camera seemed to sit on its player's feet only a quarter of the time and
was not matched (7 of 10 players in one Outback round had no aim), and a few read as a direction
pointing exactly sideways. They are now skipped. Ranked player-rounds with no aim went from 140 to
111 of 2,077, kills with an aim sample from 1,287 to 1,302 (new ones a median 4° off) and about
1,000 bogus samples at exactly ±90° of yaw are gone. Most of the 111 left have no camera of their
own in the replay: the best candidate near their feet is another player's.

Players send 10–15 samples a second. A player's samples stop about 2–4 seconds after they die
(the body is removed); the last player killed in a round keeps their character until the replay ends.

#### Warnings

`warnings[]` lists parsers that failed on a packet: `listener`, `pattern`, `error`, `count`,
`firstOffset`. The failing packet is skipped; everything else in the round is still read.

### Aim analysis (`--analyze`) *(experimental)*

Built for spotting cheaters, but usable as a self-check. Per player, per round and summed for the
match: how often the crosshair is on an enemy (overall and beyond 20 m), average angle to the nearest
enemy, crosshair passes, flick speed (`maxAngularSnap`, `avgAngularVelocity`, `p99AngularVelocity`),
snaps that land on a target, a tracking score, approach curvature, and a list of `suspiciousEvents`
with a severity. It is computed from `movements`. On Y11S3 replays players are compared at the same
moment (by `t`) and there is no pitch, so angles to targets are horizontal only.

### Excel

One sheet per round (player statistics with operator and 1vX, round info with the opening kill and
death, the kill/death feed, and trades) and a match sheet with per-player totals.

## Using it as a Go library

The module path is still `github.com/redraskal/r6-dissect`, so imports stay the same. Point your
module at a clone of this fork with a `replace` directive:

```bash
git clone https://github.com/jrawlings/r6-dissect ../r6-dissect
go mod edit -replace github.com/redraskal/r6-dissect=../r6-dissect
go mod tidy
```

```go
package main

import (
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/redraskal/r6-dissect/dissect"
)

func main() {
	// one round
	f, err := os.Open("Match-2026-11-28_14-21-05-31716-R01.rec")
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	r, err := dissect.NewReader(f)
	if err != nil {
		log.Fatal(err)
	}
	// r.ReadPartial() is faster and reads only up to the player list
	if err := r.Read(); err != nil {
		log.Fatal(err) // only dissect.ErrNoReplayData; packet failures land in r.Warnings
	}
	for _, u := range r.MatchFeedback {
		fmt.Println(u.Type, u.Username, u.Target, u.Phase, u.ElapsedSeconds, u.WeaponSlot)
	}

	// a whole match
	dir, _ := os.Open("Match-2026-11-28_14-21-05-31716")
	m, err := dissect.NewMatchReader(dir)
	if err != nil {
		log.Fatal(err)
	}
	if err := m.Read(); err != nil {
		var incomplete *dissect.IncompleteMatchError
		if !errors.As(err, &incomplete) {
			log.Fatal(err)
		}
		// some rounds were skipped; the rest are readable, see m.SkippedRounds()
	}
	_ = m.WriteJSON(os.Stdout)
}
```

`exports/` builds the parser as a C shared library exposing `dissect_read`, for use from other
languages. `examples/` shows calling the CLI from Bun and Python by piping a round file into it.

## Map blueprints

Ubisoft publishes a top-down blueprint image of every floor of every map
([maps page](https://www.ubisoft.com/en-us/game/rainbow-six/siege/game-info/maps), "download
blueprints"). The `blueprints` package places replay positions on them. The images aren't included;
`blueprints/blueprints.json` records for each calibrated map:

- `zip`: Ubisoft's download, and `floors[].image`: which file in it shows each floor
- `floors[].zMin` / `zMax`: the height range of each floor in replay coordinates
- `worldToImage`: the transform from replay `x`, `y` to pixels in those images
  (`px = a*x + b*y + c`, `py = d*x + e*y + f`), and `imageSize`, the image size it applies to
- `mapNames` / `mapIds`: how replays name the map

```go
import "github.com/redraskal/r6-dissect/blueprints"

if m, ok := blueprints.ForMap("ChaletY10", 0); ok {
	floor, px, py, ok := m.Locate(-7.0, -16.5, 0.0) // 1F, between the bar and the billiards room
	_ = floor.Image                                  // "r6-maps-chalet-blueprint-2.jpg"
}
```

Calibrated so far: Border, Chalet and Coastline. Each transform was fitted to Y11S3 replays by
matching defenders' positions on each floor to that floor's building outline in the image, then
checked by placing every bomb site in its rooms. Floors run from the lowest image up; the last
image in each zip is the roof and has no floor entry. Other maps need more calibration: where
defenders only cover part of the building, the fit is ambiguous.

## What this fork adds

On top of ImAAhmad/r6-dissect (which adds movement, aim angles, utility events, scoreboard
reconciliation, clutches and the aim analysis to redraskal's original):

- **Map blueprints**: the `blueprints` package converts positions to floor and pixel on Ubisoft's
  blueprint images (Border, Chalet and Coastline so far).
- **Round clock**: `phase` and `elapsedSeconds` on every event; plant completions are stamped at the
  last action-phase tick instead of the defuser countdown (previously every plant read 0:44).
- **Kill weapons and loadouts**: `weaponID`, `weaponSlot` and player `loadout`.
- **Damage taken** per player per round and per match (Y10S4+).
- **No all-or-nothing failures**: a failing packet becomes a `warnings` entry instead of abandoning
  the round, an unreadable or crashing round file becomes a `skippedRounds` entry instead of failing
  the match, and the pattern matcher no longer drops matches at block boundaries.
- **Kill credit check**: scoreboard reconciliation no longer moves a kill away from the player the
  kill packet names when the kill weapon is in that player's loadout and the other player neither
  carries it nor downed the victim.
- **Crash fixes**: a kill or death of a player missing from the player list, and a player who joined
  mid-match without a scoreboard row.
- **Aim and stance (Y11S3+)**: `aim[]` and `stance[]` on each player's movement, from their camera.
- **Held items, reloads and utility (Y11S3+)**: `heldItems[]`, `reloads[]` and `gadgets[]`.
- **Shots fired (Y11S3+)**: `shots[]` from each weapon's magazine count, and `shotsFired`,
  `gunHits`, `bulletsHit` (estimated) and `gunDamage` in round and match stats.
- **Hits, downs and revives with a likely shooter (Y11S3+)**: `healthEvents[]`, including downs and
  revives the kill feed misses, and team damage (`byTeammate`), which the feed mostly doesn't show.
- **Exact event times and health timeline (Y11S3+)**: kill feed events carry `t`, the round clock to
  the hundredth of a second from the packet's tick (`elapsedSeconds` only has whole seconds), and
  `health[]` lists every player's health changes on the same clock, from spawn health.
- **Match result**: `result` with the final score, the score needed to win and `endedEarly` for a
  match that ended before it was decided (a surrender).
- **Timestamped movement (Y11S3+)**: every position sample carries `t` on the round clock, samples
  are attributed to players through the replay's player-to-character table instead of entity order,
  and `yaw` comes from the character's rotation. See [How movement timestamps work](#how-movement-timestamps-work).
- Score-based revives seen during prep are ignored; a pattern registered twice no longer runs its
  parsers twice.

Ported pieces are credited to prestonwillis10/r6-dissect in the code.

## How movement timestamps work

Since Y11S3 a replay's network data is a run of chunks, each starting with a 12 byte header:
tick (u32), payload length (u32) and 0 (u32). The tick counter is shared by every stream in the file
and advances about 143 times a second. The parser finds the chunk chains around the position and
timer packets, notes the tick of every timer packet, and converts each position sample's tick to the
round clock by interpolating between them. Bytes inside a chunk can look like a header with tick 0
and a length like 0x01000000; taken as a chunk, one would swallow megabytes of real chunks and give
every sample in them the tick 0 (start of prep). Real chunks stay under 60 KB and tick-0 chunks are
empty or a few bytes, so headers over 100 KB, or with tick 0 and over 4 KB, are rejected. Each
position record names its network object; the
replay's player lists pair each player's ID with the object ID of their character, which is how
samples are attributed. The list entry after the player's ID is `39 flags slot team ff`, then
either the object ID or two floats and the object ID: flag 0x10 or 0x04 means the floats are there
(0x05 appeared in Y11S4 and, before it was accepted, left whole teams unmatched in about 40% of
ranked rounds; re-parsing 127 matches named 359 more tracks, and their kills face the victim in
371 of 377 cases). The recording player's own entry is `id 01 01 obj`. A character needs 100 large position records and 10 positions; a player who never leaves spawn (idle or disconnected) sends almost no positions, so a character with 1,000 large records and any position counts too (it gets `idle: true`). Players the lists miss are paired with the characters left over on their
side (defenders' characters exist from the start of the round, attackers' from the action phase):
directly when one player and one character are left. Otherwise a character can only go to a player
if it ends when they do (a few seconds after the kill feed's down or kill of them, or within 10
seconds of the round's end if they survived: a still player sends no positions; a body can keep
sending samples long after the kill without moving, so a character also ends where it comes to rest,
from 2 seconds before the kill to 6 after), characters with a
camera are tried first (holograms have none) and the rest if none fits, and the pairing that best
agrees with the evidence is used: each player's victims in the kill feed (their camera pointed at
the victim, or their body faced them where the camera has a gap) and the hits they took (health is recorded per player, apart from characters; an enemy
with a known character was aimed at them). Players paired the same way in every best pairing are
kept even when the others tie. When every other team is fully paired and a team has no character
on its side left, any leftover character is considered. The facing comes from the unit quaternion that follows the position in
records whose flag byte is 3. Skopos plays two bodies: an unclaimed character whose object type is
rare in the round and matches exactly one claimed character's is that player's other body, and its
samples join the player's track (10 player-rounds, all Skopos). A position near a kill can come
from the body the player isn't controlling.

Checked on 17 ranked matches (97 rounds): 98% of players matched to a character (over 33 matches
of all modes, 19 of 2,309 player-rounds are left unmatched, 2 of 1,620 in ranked, both with no
leftover character in the replay); for 96% of deaths
that didn't end the round, the victim's samples stop within 9 seconds of the kill (median 3.5 s);
killer and victim are a median 10 m apart at the kill, against 22 m for random enemy pairs; and the
killer faces the victim with a median error of 6°.

## Known limitations

- **Weapon and gadget names**: names come from a table built from 85 Y11S3/Y11S4 matches, so items
  nobody ran in those matches (and anything added later) have no name yet. Unnamed: Zero's
  secondary `263048049828` (no other operator uses that ID, so it can't be matched), and the rare
  `387336878940`. A few rounds credit an attacker's loadout to the wrong operator (around operator
  swaps), which is why an ID can turn up on an operator who can't equip it; the table was built
  from the operators that carry each ID most.
- **Movement**: timestamps, player attribution and facing are Y11S3+ only; older replays keep the
  original untimed, order-based movement. On Y11S3 about 2% of players can't be matched to their
  character (most often in arcade modes); their samples are listed without a `username`. There is no
  pitch in `positions[]`; use `aim[]` for where a player looked. Aiming down sights isn't decoded (no camera property was
  found to follow it yet).
- **Unread data**: most of the state stream (the camera data's stream) isn't decoded. Its `9F 00`
  records include movement sounds (footsteps that differ for walking, sprinting and crouching).
- **Room names**: `locationEvents` are empty on Y11S3.
- **Unknown IDs**: new maps, modes and match types show as `Map(<id>)`, `GameMode(<id>)`,
  `MatchType(<id>)` until they're added. Still unnamed as of Y11S4: game modes `32905809967` and
  `400321940654`. The Y11S4 Flex ranked queue hasn't been seen in a replay yet.
  Match types 6, 7 and 13 and the maps `376550097074`, `423767322185`, `430788891316` and
  `446546313105` were matched to R6 Tracker's match history by time, playlist and round count.
- **Hidden names**: when two or more players in a round have a blank name (see Players), a kill feed
  entry with a blank name can't be pinned to one of them and keeps the blank.
- **Drone and camera kills**: there's no destruction event decoded yet (drones stay in the data
  after they're destroyed). Drone and camera kills are matched from score, held weapon and aim
  (see above), so a kill with no aim samples is missed. Cameras added by operators (Valkyrie,
  Maestro, Mozzie's pests) aren't in `cameras[]`.
- **Kill credits** can still be wrong where a kill has no weapon evidence, because scoreboard rows
  are sometimes matched to the wrong players.

## Development

```bash
go test ./...          # dissect/test needs network for the two operator-list tests
go vet ./...
go generate ./dissect/...   # refresh operator roles from Ubisoft's site after new operators ship
```

`cmd/` holds reverse-engineering scanners (gadget hashes, drone entities, inventory packets,
deployment timelines) and `scripts/` holds helpers for working with `--dump` output.

## Credits

[redraskal](https://github.com/redraskal) wrote r6-dissect. Thanks to
[stnokott](https://github.com/stnokott) for work on it, to [draguve](https://github.com/draguve) and
the contributors at [draguve/R6-Replays](https://github.com/draguve/R6-Replays) for reverse
engineering, to [ImAAhmad](https://github.com/ImAAhmad) and [iatinandrei](https://github.com/iatinandrei)
for the Y11S3 work this fork builds on, and to [prestonwillis10](https://github.com/prestonwillis10) for
the clock, loadout, weapon, health and robustness work ported here. MIT licensed, see `LICENSE`.
