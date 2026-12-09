# Terminal view

```sh
slicer tui      # or: slicer ui
```

The only option is `--root`. `?` shows the keys. `q`, `Esc` or `Ctrl+C` quits.

## Screen

The left pane is the queue, the right pane the selected item. The view opens on
unfinished items in [ranked order](how-it-works.md#ranking).

The status line shows the shown and total item counts, the percent done, whether
the render is stale, the sort order, the view and the filters.

A queue row shows the number (`[x]` when marked), `!` for a blocked item, the
id, the status, the `tui.columns` cells and the title. A narrow pane drops the
claim and size cells.

Below the items are the roadmap's prose blocks, which you can edit, and the
items only another git worktree has, which you cannot select.

Search, filters, sort and marks last for the session. Nothing about the view is
saved.

## Look around

| Key | Action |
| --- | --- |
| `j` / `Down`, `k` / `Up` | Move. |
| `Tab` | Switch between the queue and the detail pane. |
| `i` | Cycle the detail pane: details, dependencies, history. |
| `/` | Search ids and titles; `Enter` accepts, `Esc` restores. |
| `f` | Filter; `Space` toggles, `Enter` applies, `Esc` cancels. |
| `v` | Cycle the unfinished, in-work and review views. |
| `o` | Sort; `Space` flips the direction, `Enter` applies. |
| `c` | Clear search and filters, showing done and retired items too. |
| `g` | Jump to an id. |

Filters cover status, tree, release target, wave, importance, urgency and flag.
Values in one group are alternatives; the groups and the search must all match.

Sort fields are the ranked order, id, title, status, size, importance, urgency,
effective score and effort. Blank values sort last. Sorting the view does not
change the stored queue.

## Change the roadmap

| Key | Action |
| --- | --- |
| `a` | Add an item; an empty title cancels. |
| `e` | Edit the selected field, section, note or prose block (press `Tab` first). |
| `n` | Promote the item to a slice. |
| `J`, `K` | Move down, up. |
| `T` | Move to the top. |
| `M` | Move to a position. |
| `s` | Start. |
| `h` | Hand off to review; the note is optional. |
| `x` | Reject a review; a note is required. |
| `l` | Release the claim. |
| `d` | Mark done. |
| `p`, `u` | Park, reopen. |
| `r` | Render. |

Reordering is off while the queue is filtered or searched.

Text is edited in `$EDITOR` (`vi` when unset) on a temporary file. An editor
that exits non-zero changes nothing. Emptying a note retracts it, after asking
for a reason. After an edit, press `r` to render.

## Writing

Opening the view takes no lock. Each write takes the project lock without
waiting, reads the state again, refuses during a git merge and heals a stale
render. A held lock is reported at once.

An editor save replaces the text you edited, even if it changed on disk while
the editor was open.

This differs from the Python slicer, which writes without the lock from the
state it holds.

## Wizard

`w` opens a guided wizard. An empty roadmap offers it at launch.

1. An optional heading for the roadmap.
2. For each item: title, size, trees, findings, importance, urgency, group,
   dependencies (by title), effort, then each configured section.
3. A review screen to change answers, add items or save.

`Shift-Tab` goes back. `Esc` cancels, and asks first if there are answers.
Nothing is written until you save. Saving adds the items, each with a slice, and
renders. If the save is refused, your answers are kept.

Unlike the Python wizard, the save keeps new ids clear of those in other git
worktrees.

## Catalog, roles and relays

| Key | Action |
| --- | --- |
| `C` | The catalog; `Space` cites or uncites a record for the item. |
| `R` | The [role matrix](agents.md#role-matrix); `Enter` recommends rows for the item. |
| `m` | Mark an item. |
| `Q` | Compose a relay request for the marked items, or the selected one. |
| `b` | The relay board: current runs, refreshed while it is open. |

A relay request is text to give an agent, such as `run S01..S03 as slice
relays`, with the recommended roles. Each item must have a slice, and the
project a role matrix. Finished items are left out. Composing it writes nothing.

## Colour

Set `NO_COLOR` to turn colour off.
