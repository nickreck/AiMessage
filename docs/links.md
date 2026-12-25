# Linked work

A commission or an errand can be linked to other commissions and errands, so the work of a project charts how it builds on itself. This page is about those links. A [bug](bugs.md) links to where it came from in the same spirit; work items link to each other here.

An **item** is a commission or an errand: a [commission](work.md) is a work item, and an errand is a [session](sessions.md) of no commission that is not a commission's manager, worker or reviewer. A commission's own agents cannot be linked.

## What a link is

A link joins two items. It has one of two kinds:

- **Builds on** has a direction: "this extends, enhances or continues that". An enhancement builds on the feature it enhances. The same link reads "built on by" from the other end.
- **Related to** has none: the two relate strongly, for example the same feature or area.

Two items have at most one link between them, whatever its kind or direction. A loop of builds-on links (A builds on B, B builds on C, C builds on A) is refused. Links may join items of different projects when you make them by hand.

A link is **suggested** until you keep it, or **confirmed**. A link you make yourself is confirmed at once. Removing an item removes its links.

## Suggestions

When a commission or an errand is created, the cheap model (haiku) reads it against the earlier work of the same project: up to 25 commissions and 25 errands, newest first, never the item itself. It suggests at most 3 links, each with a reason and a kind. Suggesting none is normal; a wrong link is worse than none.

- Suggestions appear marked "Suggested" until you choose **Keep** (the link becomes confirmed) or **Not related** (the suggestion is deleted).
- Suggestions come only from the same project, and only for items created after links existed; items created before are not looked at again.
- A suggestion cut short by the daemon quitting is not redone.
- No suggestion runs, and no `links_suggested` entry is written, when the project has no other commission or errand: the model is not asked.
- An errand started without a prompt asks for no suggestions.
- Otherwise a commission's ledger records a `links_suggested` entry: the model and the links it suggested ("Suggested related work: N"), "No related work found", or "Could not suggest related work" with the error when it failed.
- A pair that is already linked, or a suggestion that would close a loop of builds-on links, is skipped.

## What the planner sees

A commission's planner reads the links through `related_work`. Besides the open work that overlaps, its answer has a `linked` list: each linked item, finished ones included, with how it is linked (`builds_on`, `built_on_by` or `related_to`), its state, its objective or prompt, its status, its pull request and, for a commission, an excerpt of its plan. Suggested links are listed too and marked by their state. A link changing is not pushed to a planner; it sees the links the next time it asks.

## The API

| Route | What it does |
| --- | --- |
| `GET /v1/links?item=ID` | The links of a commission or errand, newest first, each with both ends. `{"links": []}` when there are none. 400 without `item`; 404 for an unknown item. |
| `GET /v1/links/graph?repo=REPO` | Every link with at least one end in the project, and the items at the ends of those links (sorted by kind, then title): the project's work map. 400 without `repo` or for an unknown project. |
| `POST /v1/links` | `{from, to, kind}` with kind `builds_on` (from builds on to) or `related_to`. Makes a confirmed link by the owner and returns it. 400 for another kind, a link to itself or an item that cannot be linked; 404 for an unknown item; 409 when the two are already linked or a builds-on loop would result. |
| `POST /v1/links/{id}/confirm` | Keeps a suggested link. Confirming a confirmed link changes nothing. 404 for an unknown link. |
| `DELETE /v1/links/{id}` | Removes a link, or declines a suggestion. 204; 404 for an unknown link. |

A link is `{id, kind, from_kind, from_id, to_kind, to_id, state, source, reason, model, created_at, confirmed_at?}` with `from` and `to`: `{kind, id, title, repo, status, closed, pr_number?, pr_url?}`. Every change publishes a `links` [event](events.md). The full contract is in `api/openapi.json`; see also [Daemon API](api.md).

## Command line

```
guild link ls ITEM [--json]
guild link add ITEM builds-on|related-to OTHER
guild link keep LINK
guild link rm LINK
```

`ITEM` and `OTHER` are ids of commissions or errands; `LINK` is a link's id. See [Command line](command-line.md).

## In the Mac app

An errand's overview has a **Related work** section, below the analytics. A commission's Related work is in **Commission settings…** (the More menu), not on its page. It groups the links as **Builds on**, **Built on by** and **Related to**; a group with no links is left out, and "No related work yet." shows when there are none. Suggested links come first in their group, marked "Suggested", with the reason the assistant gave.

- Click a row to open that commission or errand.
- On a suggestion, **Keep** confirms it and **Not related** deletes it.
- On a link you kept or made, **Remove link** (also in the row's context menu) deletes it. The two items stay.
- **Link to…** opens a small sheet: pick another commission or errand of the project, then "Builds on" (this item builds on the other) or "Related to". A refusal, such as "these two are already linked", shows in the sheet in the daemon's words; a refused Keep, Not related or Remove link shows under the section.

The section reloads when a `links` event arrives. A commission's own manager, worker and reviewer sessions have no section, and neither has a commission that is closed and read-only.

### The Work map

**Show work map** (in the Related work section, for a commission in Commission settings…) and **Work map** in the palette open a sheet that draws one project. The palette opens it for the selected item's project, or the first project.

- A project picker at the top changes the project.
- Each commission or errand is a card with its title, whether it is a commission or an errand, and its status. Click a card to open that item; the sheet closes.
- A solid arrow points from an item to the item it builds on. What is built on sits to the left, so a chain reads left to right from the oldest foundation to the newest work. A dashed line joins two related items. A faint line is a suggestion you have not kept yet.
- "Nothing in this project is linked yet." shows when the project has no links.

The map reloads when a `links` event arrives. It reads `GET /v1/links/graph?repo=`.
