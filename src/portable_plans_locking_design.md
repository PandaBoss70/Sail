# Portable plans: slow-storage boundary still open

Current source keeps App.mu over codec/review/admission filesystem inspection and durable save. Measured local1000plans review7.4ms/apply31.9ms is not a latency guarantee. A stalled remote/removable filesystem can stall normal UI/state/worker progress. Source does not claim otherwise.

A correct follow-up must preserve these invariants:
- Copy only review/admission inputs under lock: explicit plans, queue configuration, inherited settings, reservation URL/path sets, membership fingerprint, original restart member and exact generated IDs.
- Perform directory component checks, destination absence checks, partial-path checks and bounded retained inspection outside App.mu on immutable data.
- Reacquire and compare current configuration/reservations/member fingerprint before storing review or applying mutation. Any conflicting action means fresh review, not merge.
- File namespace can change after inspection. Avoid claiming CAS locks the filesystem. Keep final no-overwrite publication and exclusive initial partial creation. Directory-handle identity needs its own native validation.
- NewIDs must be selected before preflight and included in reviewed admission permit; never generate new unchecked IDs after an off-lock partial scan.
- Use a private unexported checked permit, not boolean skipValidation argument. Existing general batch admission remains unchanged unless separately tested.
- Restart old-member retirement and fresh member+receipt insertion must remain one state transaction, with rollback on failure. Do not cancel old entry before the off-lock scan.
- Durable save is still disk IO. Merely moving stat/glob off-lock is partial responsiveness work. Full save separation needs a serialized durable-state protocol that cannot overwrite newer worker progress or publish uncommitted in-memory entries to the dispatcher. This is a broader state-engine boundary, not a reason to unlock in the middle of existing save.
- Bounded directory inspection must report unknown/incomplete when scan cap exceeded, without calling unknown files owned or safe to delete.

Initial safe scope could move preview and retained-path inspections off-lock with CAS while leaving commit serialization explicit. Any follow-up should inject a blocked filesystem inspector and demonstrate that state reads remain responsive, plus mutate queue/reservations/member while the inspector waits and demonstrate review refusal. Add collision after preview and save-failure tests. Native Windows remains separate.
