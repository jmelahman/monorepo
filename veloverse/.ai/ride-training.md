# Saved ride training metadata

The local ride JSON is still version 1. Three optional additions use the
existing ride and profile files:

- Ride `workouts`: runs in execution order (a workout can be replaced or
  dismissed before the ride is saved). Each has `name`, an opaque
  definition `revision`, and `intervals`. Each interval has a one-based
  definition `step`, its `label`, ridden `seconds`, time-weighted
  `planned_w` (including the rider's bias), and time-weighted `actual_w`.
  Untargeted steps have JSON null for `planned_w`; zero is a real target.
  Zero-time steps are omitted; a partly ridden step keeps its ridden time.
  Group by the saved revision, not by workout name or a current definition.
- Ride `plan_session`: `plan` (plan ID), `enrollment` (profile enrollment
  ID), and `session` (one-based definition index). This is how the rider
  launched the ride, not an indication they finished the workout or that the
  checklist currently shows the session as done. Hand ticks create no link.
- Profile `active_plan_enrollment`: a lowercase 32-digit hex ID. Starting
  a plan gets a new ID even when re-enrolling in the same plan. A legacy
  active plan gets its first ID on its first explicit session launch, without
  changing its completion mask or backfilling any rides.

No fields are required for old or imported rides. Optional metadata with
invalid types or values can be ignored without affecting the base ride.
A file that is no longer valid JSON is still subject to the existing ride-file
parse rules.

The released `veloverse/v1.0.0` loader in `RideRecord.cpp` deserializes
to an `FJsonObject`: `History` looks up `summary` and known summary fields;
`LoadSamples` looks up `samples.m` and known sample columns. Neither
enumerates or rejects unknown root keys. Existing fields, file names and
FIT/GPX/Strava paths are unchanged.
