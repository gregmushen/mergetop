# queue.json v1

mergetop reads a complete queue snapshot from a local file, GitHub Gist, or
HTTPS endpoint. A Gist must embed it in a file named `queue.json`. See the
[queue setup instructions](../README.md#optional-queue) and the
[complete example](../examples/queue.example.json).

## Snapshot

The document is a single UTF-8 JSON object.

| Field | Type | Meaning |
| --- | --- | --- |
| `version` | Required integer | Must be `1`. |
| `updated_at` | Required string | RFC 3339 timestamp with `Z` or a numeric offset, such as `2026-01-15T18:30:00Z`. Set it when the publisher updates the snapshot. |
| `total` | Required nonnegative integer | Sum of all stage counts. |
| `stages` | Required array of stage objects | Stages in display order. Use `[]` with `total: 0` for an empty queue. |
| `agents` | Optional array of agent objects | Publisher metadata. mergetop validates these fields and omits them from the display. |

## Stage

| Field | Type | Meaning |
| --- | --- | --- |
| `name` | Required nonblank string | Display name of the stage. |
| `count` | Required nonnegative integer | Number of entries in `items`. |
| `items` | Required array of item objects | Items in display order. An empty stage uses `[]` with `count: 0`. |

## Item

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | Required nonblank string | Publisher's item ID. |
| `repo` | Required nonblank string | Repository label, typically `owner/repo`. |
| `title` | Required nonblank string | Display title. |
| `stage` | Optional string | Item-level stage metadata. The display uses the enclosing stage's name. |
| `agent` | Optional string | Publisher's agent label. |

## Agent

Every field of an agent object is optional.

| Field | Type | Meaning |
| --- | --- | --- |
| `name` | String | Agent name. |
| `kind` | String | Kind of agent. |
| `state` | String | Agent status. |
| `item` | String | ID of the current item. |
| `doing` | String | Description of current work. |
| `idle_s` | Integer | Seconds inactive. |
| `started` | Integer | Unix timestamp in seconds, or zero if unknown. |

## Limits

- The whole UTF-8 document, including whitespace and optional metadata, is
  limited to 256 KiB (262,144 bytes).
- The queue can contain up to 1,000 items across all stages.
- Use JSON integers for numeric fields. Required
  strings marked nonblank must contain a character other than whitespace.
  Omit optional fields with no value. Defined fields reject `null`.
- Publish a complete snapshot each time. The relative age comes from
  `updated_at`, and readers preserve the order of `stages` and `items`.

## Versioning

Valid v1 snapshots will continue to work with readers that support v1.
Readers ignore unknown fields, so publishers can add metadata without
changing the version. Any incompatible change to the contract will use a
new version number. The current reader accepts version `1` only.
