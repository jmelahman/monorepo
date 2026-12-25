## Windows trainer test (PENDING: untested until the user reports results)

Needs: the v1.1 Windows build, a PC (or the VM with the Bluetooth adapter lent to it), a smart
trainer, a heart-rate strap if handy. Close Zwift and phone apps first: a trainer accepts one
connection. About 15 minutes. Write pass or fail beside each step, with the trainer's model.

1. **Pairing: PENDING.** Open Trainer and sensors, pedal to wake the trainer, choose Use beside it.
   Expect "In use" beside its name within about 30 seconds, without "connecting" under it, and your
   watts in the cards below. Pair the strap the same way.
2. **Reconnect: PENDING.** Quit and start the game again. Expect the same trainer back without
   choosing it.
3. **Power and cadence: PENDING.** Ride flat road 2 minutes at a steady effort. Expect watts and
   cadence to follow you within a second or two and agree roughly with the trainer's own app or a
   head unit. Stop pedalling: both fall to 0.
4. **ERG: PENDING.** In Settings, set ERG in workouts to on, and start a workout. Expect resistance
   to settle at each step's target within about 10 seconds, and to hold when you change cadence.
   Press E: resistance lets go; E again: it returns. Press ] : target and resistance rise 5%.
5. **Grade: PENDING.** Leave the workout and set Climb difficulty to 100% in Settings. Ride from
   flat onto a climb. Expect resistance to rise with the slope and ease on the descent. At 0% the
   same climb should feel nearly flat.
6. **Dropout: PENDING.** Turn the trainer off for 20 seconds, then on. Expect the ride to go on
   with a dash for power, no crash, and reconnection by itself within about 30 seconds. While it's off, Trainer
   and sensors shows "connecting" under its name.
7. **No Bluetooth: PENDING.** Turn Bluetooth off in Windows with the game running. Expect
   "Bluetooth is off in Windows" on Trainer and sensors, and no crash. Turn it on again: the trainer
   comes back by itself. On a PC with no adapter the page says "No Bluetooth adapter found".
8. **Phone page: PENDING.** With the phone on the same Wi-Fi, open the address in the "Phone bridge"
   row of Trainer and sensors in the phone's browser. If Windows asks about Veloverse and the
   network, allow it on private networks. The phone warns once about the game's own certificate:
   go on. Expect the bike computer page, live while you ride. In Chrome on Android, connecting the
   trainer from the page should bring its watts into the game.

If a step fails: note the step and the time, and keep the game's log
(`Veloverse\Saved\Logs\Veloverse.log` in the game's folder, or under `%LOCALAPPDATA%\Veloverse`).
Its `RIDE ble:` lines say what Bluetooth did, and its `PHONE BRIDGE:` lines what the phone page did.
