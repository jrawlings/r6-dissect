# Roadmap

Features to add to this fork. Ticked when shipped.

## New features

- [ ] **Loadouts: weapons with attachments, and gadgets.** Each player's primary and secondary with
  sight/scope, barrel, grip and underbarrel, and their gadget, by name.
  - Now: `players[].loadout` holds four numeric item IDs (primary, secondary, gadget, ability), and
    kills record a `weaponID` and its slot. No names, no attachments.
  - Needs: a table from item IDs to names, built from loadouts you know you ran (and operators with
    only one choice), and finding where attachments are written.
- [ ] **Recoil control, vertical and horizontal.** How far the crosshair climbs and drifts sideways
  during a burst, and how well it is pulled back down.
  - Now: camera direction is exported about 5 times a second (`aim[]`, thinned to 0.2 s) and there
    are no shot times.
  - Needs: full-rate camera direction (about 29 a second in the replay) during sprays, and each shot's
    time (see the next item).
- [ ] **Bullets: shots fired, hit ratio, spread and trajectory.** Shots per fight, shots to hits,
  how widely shots scatter around the target, and where they went.
  - Now: hits are known from health drops (`healthEvents`); shots fired are not.
  - Needs: shot or ammo-count records (reloads are already decoded, so the magazine may be close
    by); the impact records seen today (a numbered series with positions, busiest during fights)
    may give where bullets landed.

## Open from earlier work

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
