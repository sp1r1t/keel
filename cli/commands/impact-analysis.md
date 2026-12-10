---
description: Analyse the impact of a proposed change, clarify open questions with the user, and write the analysis into the plan file
argument-hint: [plan path or name]
---

# Impact Analysis

Analyse a proposed change described in a plan file, clarify the open questions with the user, then
write the analysis back into the same file. `/plan-execution` reads it next, and `keel run` executes
the plan it writes. You are in the planning phase: your questions and the user's answers here are the
most valuable tokens of the whole change, because every worker step inherits their quality.

## Arguments

`$ARGUMENTS` — optional. A path is used as given; a bare or partial name is looked up in `plans/`
(`add-login` means `plans/add-login.md`).

## Process

### Step 1: Locate the plan file

**If `$ARGUMENTS` is given:** a path is used as it is. A name: look for `plans/<name>.md`, then for
files in `plans/` whose name holds it. With several matches, list them and let the user choose with
AskUserQuestion. With none, ask whether to create `plans/<name>.md` from a description the user gives.

**If `$ARGUMENTS` is empty:** list the `.md` files in `plans/` and let the user choose with
AskUserQuestion; if there are none, ask what the change is and create `plans/<name>.md` with a short
problem statement.

### Step 2: Load context

1. Read the plan file in full.
2. Read the project documentation that bears on the change (the README, architecture notes, schemas).
3. Where the plan references an external URL, try WebFetch. The sandbox may have no network beyond the
   Claude API: if a page cannot be fetched, ask the user to paste what matters.
4. Read every file, module or component the plan names, and the tests that cover them.
5. **Verify every claim about the current code.** A plan often quotes an older document. Check each
   statement about what the code does today against the source. Where a claim is out of date, say so in
   the analysis and use the real behaviour; do not silently rewrite the quoted text.
6. Find the tests that cover the affected behaviour and note which will need to change, and which
   behaviour has no test.
7. Find how the project is verified: its test command, its linter, its formatter, and whether its
   makefile has the goals `workflow-serial-gate` and `workflow-final-gate` (the gates of a run).
   Note what exists; `/plan-execution` needs it.

### Step 3: Evaluate the problem statement

Understand the intended functionality (what the change must do and what the user sees), the
constraints, the implicit assumptions about the existing system, the scope, and the anti-goals: what
must NOT happen as a result of the change.

### Step 4: Identify open questions and decisions

List ambiguities (unclear or conflicting requirements), missing information, design decisions that
could go more than one way, concerns (contradictions with the architecture, risks), edge cases the plan
does not address, test gaps, data and interface changes with their compatibility, system-wide
requirements (performance, security, access), documentation gaps, and anything that risks a stated
anti-goal (name the anti-goal and the conflicting change).

### Step 5: Interactive clarification

Clarify the open questions with AskUserQuestion, in rounds: up to 4 questions per round, the most
important first. After each round, check whether the answers raise follow-up questions, and continue
until every significant ambiguity is resolved. Record every answer; the answers become part of the
analysis. Priority: core functionality, scope, integration with existing components, edge cases and
errors, non-functional requirements.

### Step 6: Out-of-scope resolution

For each item that looks out of scope, classify it with the user (AskUserQuestion) as **Next** (right
after this change), **Later** (planned, not now) or **Never** (not planned). For Next, give a rough
impact analysis (where it would be implemented, what of the current work it extends, which current
decisions must accommodate it). For Later, a feasibility check (whether the current work would block or
complicate it). Where a current gap conflicts with a Next or Later item, ask the user and update the
gaps. Ask whether to save each rough analysis as its own file in `plans/`; if not, summarise it in the
Scope Refinements.

### Step 7: Write the impact analysis

If the plan file already has an `## Impact Analysis` section, replace it entirely; otherwise append it
below the existing content:

```markdown
---

## Impact Analysis

_Generated: YYYY-MM-DD_

### Clarified Requirements

[The questions resolved in Step 5, grouped by topic. Each item states the question and the answer.]

### Functional Gaps

#### Gap N: [Title]

**What to implement**: [observable behaviour]

**Verification criteria**:

- [acceptance criteria as concrete, testable statements]

**Examples**:

- [first, simple examples that show the current behaviour beside the new one]
- [then edge cases and boundary conditions]
- [every verification criterion has at least one example]

**Implementation guidelines**:

- [structure, flows and patterns to follow, with references to existing files]

---

[Repeat for each gap]

### Affected Files

#### Information sources

- `path/to/file` — [why it is relevant]

#### Files to modify

- `path/to/file` — [a short summary of the change]

#### Files to delete

- `path/to/file` — [reason]

#### New files needed

- `path/to/file` — [purpose]

### How the project is verified

- [test command, lint command, format command, and the gate goals if the makefile has them]

### Anti-goals Evaluation

- **[Anti-goal]**: Respected / At risk
  - [If at risk: the gaps or changes that create the risk, and the scope adjustment that resolves it]

### Risks

- [A factual risk, with no mitigation strategy]

### Scope Refinements

#### Next (implement after the current change)

- [Item] — [summary of the rough impact analysis]

#### Later (future planned work)

- [Item] — [summary of the feasibility check]

#### Never (not planned)

- [Item] — [short reason]
```

Leave out a section that has nothing in it, apart from Functional Gaps.

### Step 8: Consistency review

Read the whole Impact Analysis section again and check every example across every gap for
contradictions (two examples that expect different behaviour for the same input), incompatible
assumptions (different data formats, roles, error conditions or states for the same thing) and
terminology drift (one concept under two names; use one). Fix what you find in the file and tell the
user what you corrected.

### Step 9: Present

Read the updated file to confirm the section was written correctly. Tell the user how many functional
gaps, affected files and risks the analysis holds. Suggest `/plan-execution <plan>` as the next step.

## Rules

- **Do not write an implementation plan.** This command states WHAT must change, not how to sequence
  the work; `/plan-execution` does that.
- **No code or pseudo-code** — behaviour and decisions only.
- **No mitigation strategies** in Risks — state the risks.
- **Keep file descriptions short.** Do not detail individual changes. No release sequence.
- **Replace an existing Impact Analysis**; treat it as outdated.
- **All output goes into the same plan file.** The only exception is an out-of-scope document the user
  asked to save in Step 6.
- **Verify claims about the current code** before you treat them as constraints.
- **Resolve every out-of-scope item** as Next, Later or Never with the user.
