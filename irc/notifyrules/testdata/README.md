# Notification rules test cases

`cases.json` holds language-neutral test cases for the `weblounge.org/notify`
metadata key. Ergo's `irc/notifyrules` runs the `decode`, `decide` and
`mentions` cases and skips `encode` (Ergo never writes the key); clients
that write the key run all four. Copy the file verbatim rather than editing a
copy, so every implementation runs the same cases.

## Top level

| Field | Meaning |
|---|---|
| `version` | Schema version of this file, currently `1`. A reader should accept only versions it knows and fail on any other. |
| `description` | What the file is, for people. |
| `value_budget_bytes` | Maximum size of an encoded value, in bytes (330); `encode` cases are checked against it. |
| `cases` | The cases, in any order. |

Every case has `kind`, a unique `name` and a `description`. All names are
used as given: the codec never casefolds, its callers do.

## Shared shapes

- **level**: `"every"`, `"mentions"`, `"nothing"`, or `null` for unset (fall
  back to the next less specific level).
- **rules**: `{"level": <level>, "conversations": {<name>: {"level": <level>, "muted": <bool>}}}`.
  `level` is the network level. A conversation appears only when it differs
  from the default, so a merely muted one has `"level": null` and
  `"muted": true`, and no entry has both `null` and `false`.

## Kinds

| `kind` | Inputs | `expected` |
|---|---|---|
| `decode` | `value`: the key's value (`""` when absent) | the decoded rules |
| `encode` | `rules`; optional `previous`, the stored value being rewritten | see below |
| `decide` | `rules`, or `value`, a key value to decode into them; `default`, the server's default level (never `null`); `conversation`, `{"type": "channel" \| "direct", "name": <name>}`; `line`, `{"own": <bool>, "mentions_self": <bool>}` | `"silent"`, `"chatter"`, `"mention"` or `"direct"` |
| `mentions` | `text`, the line as sent; `me`, the casefolded nick or account | whether the text mentions `me` |

An `encode` writes the known fields from `rules` and then the unknown fields
of `previous`, verbatim and in their order. Its `expected` is one of:

- `{"action": "set", "value": <string>}`: write this value.
- `{"action": "delete"}`: remove the key (default rules, no unknown fields).
- `{"action": "refuse", "reason": "budget"}`: the value would pass
  `value_budget_bytes`; send nothing.
- `{"action": "refuse", "reason": "newer_format"}`: `previous` isn't
  version `1`, so it can't be rewritten safely; send nothing.

The `mentions` harness lowercases `text` before matching, as Ergo does
before it looks for a name, so other implementations must lowercase it
the same way: character by character, with Unicode's simple case mapping
(the cases avoid characters such as `İ`, whose full mapping differs).
