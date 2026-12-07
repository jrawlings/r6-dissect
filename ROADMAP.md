# Roadmap

Features to add to this fork. Ticked when shipped.

## New features

- [x] **Loadouts: weapons and gadgets** by name (`primaryName` etc., `weaponName` on kills).
  Attachments are not decoded yet (see below).
- [ ] **Attachments (sight, barrel, grip, underbarrel): in the replay (the in-game replay viewer
  shows a laser appear mid-match), but not found yet.** Notes:
  - Done: item names (`primaryName` … `abilityName`, kill `weaponName`) for about 200 IDs: every
    ability, all 14 secondary gadgets and nearly every gun, matched against Ubisoft's operator
    loadouts and, where one operator had two candidates, the damage per hit in `healthEvents`.
  - Left: names for items not yet seen (Zero's secondary `263048049828`).
  - Known so far (from your Grim loadout, Oregon 30 Nov 16:14, Round 1):

    | ID | Item |
    |---|---|
    | 1366019328 | 552 Commando (primary) |
    | 127174503972 | Bailiff 410 (secondary) |
    | 133651070240 | Claymore (gadget) |
    | 374667788026 | Grim's hive launcher (ability) |
    | 249219679725 | Drone (every attacker) |

    That round you ran a magnified B sight, vertical grip and flash hider. They are not separate items
    in the replay, and none of the weapon record's dozen properties differ between players (one is just
    the slot number). Also checked, all without a trace of attachments: every item (asset) record in
    the round (only loadout items and drones), the weapon's state object across 4,285 weapons in 56
    matches (ammo counts plus about 15 properties; none differs between players carrying the same gun,
    34bc4baa is fixed per gun), the weapon's two child-object slots (ammo state only), every mention of
    the gun's ID, and the header's player entries. Attachments may not be in the replay at all. The
    test that would settle it: the same gun in two matches with exactly one attachment changed,
    comparing everything tied to that player and weapon.
  - Settled (4 Dec 2026, Team Deathmatch on Coastline, Buck's C8-SFW): started with magnified B,
    flash hider, no laser; added a laser about halfway; swapped the flash hider for the compensator
    near the end. The gun has one item record for the whole match, and its state is identical at all
    13 spawns apart from a flag that turns on at the first spawn. Nothing changes at either attachment
    change. So they are not on the gun's own records. But the in-game replay viewer shows the
    laser appear, so they are recorded somewhere else.
  - Found: player property `80741577` goes 1 then 2 exactly when you changed attachments (239–240 s
    and 424–425 s), and for other players when they changed loadout: the loadout screen being
    opened and confirmed. It marks *when*, not *what*.
  - Ruled out: the player's components (gameplay counters), the per-player 64-bit value
    `eed445c8` (yours never changes), item records (none new for your gun), and every
    property-record value near your spawns.
  - Also ruled out: anything sent on your player, inventory or guns in the seconds after each
    confirm (only the confirm itself), the gun's per-life link object (created once per spawn,
    never updated or given children), and readable names (none in the decoded data). The parser
    decodes every compressed section of the file.
  - The file has two streams: a small one (about 2 MB; players, inventories, guns, the handles
    above) and a large one (about 168 MB; world objects with their own handles, records of the form
    handle, length, `xx 73 85 fe` tag, payload). None of the small stream's handles appear in the
    large one. A byte-level comparison of both found no value that changes at both attachment changes.
  - Candidate: large-stream record type `e01f6a4de3bcfe15` (tag `60 73 85 fe`) appears only at 3 of
    the 5 spawns after the laser was added (249.37, 329.81, 442.19 s) and at none of the 7 before,
    with an identical payload each time (including what looks like a 45° rotation). Missing at
    380.85 and 430.00 s. Ruled out: the laser was on for every life after it was added (confirmed),
    so this is something else, most likely a spawn-point effect.
  - Status: after searching both streams, the attachment setup has not been found. Either it is
    encoded in a way none of these searches catch, or the replay viewer takes it from outside the
    file and only the moment of each change (`80741577`) is in the replay.
- [ ] **Recoil control, vertical and horizontal.** How far the crosshair climbs and drifts sideways
  during a burst, and how well it is pulled back down.
  - Now: camera direction is exported about 5 times a second (`aim[]`, thinned to 0.2 s) and there
    are no shot times.
  - Needs: full-rate camera direction (about 29 a second in the replay) during sprays; shot times
    are now in `shots[]`.
- [ ] **Bullets: spread and trajectory.** How widely shots scatter around the target, and where
  they went.
  - Done: shots fired (`shots[]`, `shotsFired`) from each weapon's magazine object
    (`1ED17FD6` links it to the weapon, `77CA96DE` is its count), and gun hits and damage per
    player from `healthEvents`.
  - Estimated: bullets per hit (`bullets`, `bulletsHit`) from a per-weapon damage table; exact
    bullets hit would need impact records. Health is written about 15 times a second. The reserve count may be `400AC829` on the same object (unconfirmed). The
    impact records seen today (a numbered series with positions, busiest during fights) may give
    where bullets landed.

## Open from earlier work

- [x] **Rounds dropped without anyone noticing.** A round of 12/2 15:35 failed once during a full
  re-parse and read fine on its own. A failed round is now retried once before it becomes
  `skippedRounds`, and the archive's `ingest.py` reports matches with skipped rounds or fewer rounds
  than replay files.
- [ ] **Solo/Duo or Flex.** Every Y11S4 ranked replay says match type 22, Flex or Solo/Duo (checked on two Flex
  and three Solo/Duo matches from 12/5: headers identical apart from IDs, times and the map; nothing in the
  decoded data found yet). Renamed `RankedSoloDuo` to `RankedSoloDuoOrFlex`. Until the queue is found in the
  replay, take it from R6 Tracker by match ID.
  - Ruled out (7 Dec 2026, the only two Flex matches this season, Bank 12/5 14:53 and Border 12/5 15:57, against
    Solo/Duo Kafe 15:14 from the same session and three others): every header key and each player's header
    entry; RP stored anywhere (none of the Solo/Duo RP values are in the file); readable text; 8-byte values
    found in both Flex files and no Solo/Duo file (only floats and per-session handles); and all ~600 property
    records (`22|1a hash type value`): no property or value is in both Flex matches and absent from all four
    Solo/Duo ones. Two first-round leads (property `6fd528eb` = 5 only in Solo/Duo; object type `b08000a8`
    only in Solo/Duo) both turn up in the Flex matches' later rounds.
  - Status: the queue is most likely a matchmaking setting the replay never records.
- [x] **Whole teams without movement names.** Player-list entries with flag 0x05 were skipped, so
  about 40% of Y11S4 ranked rounds had a team's tracks unnamed. Fixed; 7 of 469 ranked rounds still
  miss one or two players.
- [x] **The last unmatched players.** Fixed three causes: the recording player's list entry
  (`id 01 01 obj`), bodies that keep sending samples after the kill, and kills where the killer's
  camera has a gap (the body's facing stands in). 30 more tracks named across the archive; one swap
  corrected (Chalet 12/6 11:36 round 3, you and Ryne.83).
- [x] **Players with no character.** Players who stayed at spawn (idle or disconnected) send only
  a few positions and were dropped by the character filter. Now kept when they stream 1,000+ large
  records: Nexivion (Oregon 11/29 18:29 round 4), WNERMAN (Oregon 11/30 round 1), xannyluver420 (Kafe
  12/5 14:24 round 1) and three 3v3 players are matched and flagged idle. Left: 2 of 521 ranked
  rounds, both with no character to match (xannyluver420 Kafe 12/5 14:24 round 2, disconnected in
  prep; nutty-swxngs Bank 12/5 14:53 round 2, gone 1 s after spawning).
- [ ] **Aiming down sights.** Waiting on moments you know you were or weren't aimed in, in the
  Consulate 17:03 stretches.
- [ ] **Camera flips.** Stretches where the camera swings past straight down are dropped instead of
  recovered.
- [ ] **Operator cameras.** Kills on Valkyrie, Maestro, Zero, Mozzie and other placed cameras
  (only the map's built-in cameras are detected).
- [ ] **Gas and laser damage over time.** 40 ranked hits have the cause but no one credited (Smoke,
  Lesion, Maestro): their gadgets are often not tracked.
- [ ] **Fire without a source.** 58 fire hits with no gadget found (Volcan shields, Capitão).
- [ ] **Explosives and falls.** Rules built but not checked on a confirmed grenade, C4, claymore or
  fall.
- [ ] **Who set off a pipe.** Credited only when a gadget or trap hit the player just before, or the
  kill feed names them; not when someone shoots the pipe.
- [ ] **Map hazards beyond gas pipes.** The second kind of hazard object (type 192) isn't named yet.
