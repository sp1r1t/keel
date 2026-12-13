# Tutorials

Keel's tutorials prove a feature works by running it for real, and teach it with the evidence of that run. The first one is the Fox Hop tutorial: `~/projects/keel-tutorial` (the project), `~/projects/keel-tutorial-guide` (the page and its tools).

## Principles

- **A real run, not a mock-up.** Every recording, screenshot and number comes from one actual session on a real account. A refusal, a slow step or a surprise stays in, explained; it is what the user will meet.
- **A small, fun product.** The tutorial builds something the user can try at the end, such as a game playable on a phone. The finished product is served next to the page and linked from its top and its end.
- **The user's path, in order.** Chapters follow what the user does: set up a project, make a plan, execute it, see the budget limits, deal with a limit, review and use the result.
- **First-time-user text.** Flat facts and commands, no development history, no internals beyond what the user needs to act. Each chapter says what to run, what happens and what to look at.
- **Phone first.** The page is read on an Android phone: one column, headings and bullets instead of wide tables, terminal recordings scaled to the screen width, commands wrapped.

## Page

- One static HTML page with a stylesheet, no build step and no external assets.
- Top: title, one sentence of what the run shows, the product's gameplay video, a button to the product, the chapter list, and a note on how to read the recordings.
- Each chapter: a short explanation, the commands in copy blocks, then recordings with a caption that says what to notice.
- End: review and merge, screenshots of the product, the button again.
- The product is copied into `site/<product>/` so the page and the product are served together from one folder.

## Recordings

Terminal sessions run in a detached tmux window of 100 columns and 30 to 34 rows, with a plain prompt that shows the project path.

- `tools/record.sh <tmux target> <out.jsonl>` snapshots the pane with its colours every 0.5 s and writes only changed frames, as `{"t": seconds, "screen": "..."}` lines. It writes its PID to `<out>.pid`; stop it with `kill $(cat <out>.pid)`.
- `tools/type.sh <target> "<text>"` types a command at human speed and presses Enter, so the replay looks like a person at work.
- `tools/waitidle.sh <target> [seconds]` waits until the pane shows a question or stops changing, for driving interactive agents.
- `tools/cast2js.mjs <in.jsonl> <out.js> <name> [from] [to] [maxGap]` turns a time range into a replay: frames converted from ANSI to HTML, pauses longer than `maxGap` (default 2.5 s) shortened. With `from` equal to `to` it writes a still: the one frame shown at that moment.
- `site/player.js` plays every `<div class="cast" data-cast="name">`: play, pause, a scrub bar and speed (2× by default). It shows the last frame before playing, so a recording reads as a screenshot of its result. A still has no controls.
- One recording per chapter step (setup, brief, impact analysis, plan execution, run, review). Stills mark the moments a caption talks about: a question, an approval, a refusal, a budget view.

## Product screenshots and video

- The product runs on a port claimed with `~/.suave-development/device port claim`, served detached with a 72-hour limit, and is linked by the machine's LAN address.
- Screenshots come from a Playwright browser at phone size (390 × 780).
- The gameplay video is a burst of Playwright screenshots (about 24 per second) while a script plays, encoded with `ffmpeg` to VP9 WebM and shown muted, looping and autoplaying.

## Running a tutorial

1. Create the product's project as a user would, in the recorded terminal.
2. Drive the planning agent through tmux: type the brief, answer its questions, approve its proposals. Answer as the user would; note every question and its quality.
3. Run the plan in the recorded terminal and record the budget views during and after the run.
4. Review and merge the branch, serve the product, take the screenshots and the video.
5. Cut the recordings into chapters and stills, write the page, check it at phone width.
6. Keep a separate friction list while running (`notes-friction.md`): every prompt, refusal, manual step or wait that made the run less smooth. The list is input for improving Keel, not part of the page.
