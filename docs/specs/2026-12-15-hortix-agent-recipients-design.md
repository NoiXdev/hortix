# Hortix: encryption recipients per agent (design)

Status: approach chosen by the owner on 2026-12-15 ("ein host pro kunde, also
eher ein key pro agent"; settable in the web interface too). The calls marked
**(call)** were made by Claude and are open to the owner's correction.

## Intent

Hortix runs for customer projects, possibly with one central hub that several
customers' hosts connect to. Each customer has their own host(s). Today every
archive of a hub is encrypted to the same keys: the hub's own key plus the
global `encryption.recipients`. A customer therefore cannot hold a key that
opens their archives and nobody else's, and restoring one customer's archives
without the hub means handing out a key that opens every customer's archives.

Goal: an archive is additionally encrypted to keys that belong to the agent
(host) that made it, so each customer can hold a key of their own.

## Goals

- Per-agent extra recipients (age recipients, X25519 and post-quantum hybrid,
  same kinds as `encryption.recipients`).
- Settable in the web interface (host page) and declarable in the hub's config
  file before the agent enrolls (the infra role `noixdev.infra.hortix` passes
  the config file through and relies on it).
- Additive: the hub key and the global recipients stay on every archive, so
  restore through the hub keeps working.
- Works in hub mode and all-in-one mode. Standalone agents already have a
  per-host key: their own config's `encryption.recipients` (no change).
- An operator can see which recipients an archive was encrypted to.

## Non-goals and anti-goals

- No "hub cannot read" mode (removing the hub key from some archives).
- No re-encryption of existing archives; the UI says so where keys are edited.
- No change to the infra role.
- No per-policy or per-job recipients now (the owner chose per agent because
  each customer has their own host). Per policy stays a possible later
  addition for shared hosts: it would add to the list (hub + global + agent +
  policy) without changing this design, but needs a proto field and a gate for
  old agents, which ignore unknown fields.
- Anti-goal: a customer's key must never be added to another customer's
  archives, not even through a naming mistake (see "Config matching").

## Approaches considered

1. **Per policy** (the brief's proposal): `PolicySpec.recipients`, the agent
   adds the job's policy keys. Needs a proto change, and an old agent ignores
   the unknown field and silently drops the keys, so it needs a capability or
   minimum-version gate. Forces a policy per customer (duplicated schedules,
   retention and targets). Fits shared hosts, which the owner does not have.
2. **Per agent through the existing recipient list (chosen).** The hub already
   sends each agent an `EffectivePolicy.recipients` list and every agent
   (also old versions) encrypts each archive to exactly that list. The hub
   appends the agent's own recipients to it. No proto change, no version gate,
   old agents work unchanged.
3. **Per agent as a new proto field.** Same model as 2, but a separate field;
   it would bring back approach 1's old-agent problem for no gain. Rejected.

## Design

### Data

- Two tables (migration 00020) **(call)**, tables rather than JSON columns to
  match how the catalog stores lists:
  - `agent_recipients` (`agent_id` FK agents, `recipient`, `position`): keys
    added in the web interface.
  - `config_agent_recipients` (`name`, `recipient`, `position`): the config
    file's `encryption.agents`, replaced as a whole on every reconcile.
  The config keys are matched to an agent by name when the effective policy
  is built, so enrolment, rename and revoke need no copy step, only a push.
- Duplicates of a hub-wide recipient are allowed and removed when the list is
  built. **(call)**

### Config file

```yaml
encryption:
  recipients: [age1...]          # all archives, as today
  agents:                        # new, optional
    - name: shop-prod            # the agent's name as shown in the hub
      recipients:
        - age1...                # customer A's key
```

- `encryption.agents[].name` is required and unique within the file;
  `recipients` must be non-empty; each entry is validated exactly like
  `encryption.recipients` (parses as an age recipient; X25519 or hybrid).
- On load and reload the hub reconciles: for every config entry it finds the
  active (not revoked) agents with that name.
  - Exactly one: its managed recipients become the config list (replacing any
    earlier managed ones; UI-added ones are kept).
  - None (not enrolled yet): nothing to apply now; applied when an agent with
    that name enrolls or is renamed to it.
  - More than one: applied to none of them, and every matching agent shows a
    problem "encryption keys from the config file match more than one host
    named <name>; rename the hosts" (host list and host page, hub log warning).
  **(call)** — "apply to all" could hand customer A's key to customer B.
- A config entry removed from the file removes its managed recipients on the
  next reload.
- After a rename or a revoke the hub pushes to all agents, because the match
  of other agents with the old or new name can change; an enrolling agent
  gets its list with its first policy.

### Web interface and API

- Host page: a section "Encryption keys" listing the hub-wide recipients
  (read-only, "all hosts") and this host's own keys; admins can add and remove
  the host's own keys (one age recipient per entry). Config-managed keys show
  "managed by config" and cannot be removed in the UI. Help text: "Archives of
  this host are encrypted to these keys as well as the hub's keys. Archives
  made before a change keep the keys they were made with."
- API: `GET /agents/{id}` returns `recipients` (own: value, managed) and the
  match problem if any; `PUT /agents/{id}/recipients` replaces the host's
  non-managed list (admin only, 422 on an invalid recipient, audit-logged).
  **(call)** Exact route shape is the builder's.
- Viewers see the list; only admins edit.
- en/de strings.

### Hub: building the list

- `EffectivePolicy.recipients` for an agent = hub recipient + global
  `encryption.recipients` + that agent's recipients (managed then UI-added, in
  position order), deduplicated, first occurrence wins.
- The policy revision covers the list already, so a change pushes a new
  revision to that agent (the pusher pushes the one agent after a UI edit, and
  all agents after a reload, as today).
- All-in-one: the embedded agent is an agent like any other and gets its own
  list the same way.

### Visibility: which keys open an archive

- `archive.Manifest` gains `recipients []string` (the public recipient strings
  the archive was encrypted to). The agent writes it; the hub already stores
  the manifest JSON with each run.
- The UI shows the recipients on the archive/run detail, marking the hub key
  and the global ones; the API exposes them.
- `hortix archive inspect` prints them.
- Archives from earlier versions show "not recorded".
- **(call)** No unencrypted sidecar file: age headers do not reveal recipients
  and the manifest is inside the encrypted archive, so without the hub and
  without any key nobody can tell which key opens a file. A customer simply
  tries their key (`archive inspect --identity`); a sidecar would add files
  every target and retention path must handle.

### Unchanged

- Restore: the hub hands the archive's file key to the restoring agent as
  today. A safety (pre-restore) archive is made by the restoring agent and so
  carries that agent's keys.
- `hortix backup` (one-shot CLI) and standalone agents use the config's
  `encryption.recipients` as today.

## Constraints

- Backward compatible: no `encryption.agents` and no UI keys means exactly
  today's behaviour and today's revision for every agent.
- Old agents need no update (they already encrypt to the whole list).
- Recipients are public; no secret is stored or logged by this feature, but
  the audit log records add/remove with the recipient value.
- Public copy (README, docs) names no implementation stack.

## Tests

- Unit: list building (order, dedup, empty), config validation (bad
  recipient, empty list, duplicate name), reconcile (one, none, ambiguous,
  removed entry, rename, enrol), API (422, viewer forbidden, managed not
  removable), manifest recipients written, inspect prints them.
- E2E: two agents with different keys; agent A's key alone decrypts A's
  archive and fails on B's; the hub key decrypts both.

## Docs

- noix-docs: configuration reference (`encryption.agents`), the hosts guide
  (encryption keys section), security page (per-customer keys), known
  limitations if any remain.
- README feature list: one line. CHANGELOG: comes from the commit messages at
  release.

## Left to the builder

Route and component shapes, migration details, where the reconcile hook sits,
UI layout within the host page.

## Done when

Keys work from the config file and the web interface in hub and all-in-one
mode, the tests above pass, docs are updated, and a release candidate is
published on the owner's OK.
