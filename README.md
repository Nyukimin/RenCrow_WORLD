# RenCrow_WORLD

RenCrow_WORLD owns the independent living-world state. The current implementation is the R05 one-shot inspect command, the R06 durable EventStore library, the R07 explicit-config HTTP source foundation, and the R08 CORE projection inbox input foundation. It is not a deployed service or a production WorldSnapshot source.

The implemented WORLD source foundations are [docs/R05.md](docs/R05.md) for the one-shot inspect command, [docs/R06.md](docs/R06.md) for the durable EventStore library, [docs/R07.md](docs/R07.md) for authenticated HTTP, and [docs/R08.md](docs/R08.md) for the ordered CORE projection inbox. The identifier compatibility decision is [docs/ID.md](docs/ID.md). The adopted v1.4 design target for future WORLD work is [docs/implementation-spec-v1.4.md](docs/implementation-spec-v1.4.md); it is not a current API or running service. R06+ stages there cover durable events and state, authenticated HTTP, CORE projections, and later activity and spatial work. The R04 mock bridge in CORE and PORTAL is a separate proof of concept.

This repository has no deployed WORLD runtime or production connection to CORE or PORTAL. The R06 store is a library with a single logical writer. The R07 listener requires an explicit config, has no canonical production port, and its routes remain provisional. R08 accepts provisional full WorkSet v2 and LifePolicy projections with separate ordering and acknowledgement semantics; CORE schema/permission adoption and R09/R10 behavior are not implemented.

The executable identity option and provisional HTTP health route contract are documented in [Build identity](docs/build-identity.md).

## StoryPlayer draft input

Use Python 3.10+ with an already authorized local R07 snapshot response.
Pass the expected **canonical** IDs, including the epoch, from trusted configuration.

```sh
umask 077
python3 tools/story_reference.py world-1 timeline-1 epoch-1 < snapshot.json > private-ref.json
python3 tools/test_story_reference.py
```

This offline projection keeps only scope, state sequence and WORLD's reported
hash. It never sends data or writes to the store. Keep the reference private.
Source authenticity and read permission remain the caller's responsibility.
The helper checks shape and scope, not the state hash calculation. No actor
state, event payload, bearer token or story fields cross the boundary.
The range is snapshot-only. R07 does not supply the authoritative snapshot ID
and WorldSpec revision required to publish a v1.4 binding. See the companion
RenCrow_StoryPlayer tools/studio for private draft use.

See [StoryPlayer draft reference decisions and cross-repository test](docs/storyplayer-draft-reference.md) for the rationale, limitations and verification steps.
