---
name: implement-stream
description: 'Execute an implementation stream task file (e.g. under `docs/tasks/`): optionally create an isolated git worktree under `.worktrees/` when on a stream branch, iteratively implement and test each task with incremental commits, review the full diff against the task spec and owned-path rules, and only claim success once all exit criteria pass and the working tree is clean.'
---

# Implement Stream Task File

Follow this workflow whenever given a task file (such as `docs/tasks/00-foundation.md` or `docs/tasks/01-contracts.md`) to implement.

---

## 1. Read Context & Boundaries First

1. Read the assigned task file completely, noting:
   - **Branch** (e.g. `main` vs `stream/1-contracts`)
   - **Depends On** prerequisites
   - **Owned Paths**
   - Every task item (`Task X.Y`) and all **Exit Criteria**
2. Read [AGENTS.md](../../AGENTS.md), [PLAN.md](../../docs/PLAN.md), and the relevant sections of [DESIGN.md](../../docs/DESIGN.md).
3. If `backend/internal/domain/` exists (Phase 1 and Phase 2 streams), read its models, sentinel errors, and interfaces so your implementation conforms strictly to the shared contracts without modifying `domain/`.

---

## 2. Prepare Workspace / Optional Worktree (`.worktrees/`)

Determine where edits and commands should run (`TARGET_DIR`):

- **Stay in the current checkout (`TARGET_DIR = <current workspace>`) when**:
  - The task file specifies `Branch: main` (e.g. Phase 0 foundation), **or**
  - The current checkout is already on the target branch (or inside an isolated subagent/worktree workspace created for this stream).
  - Verify `git status` is clean before starting.

- **Create or reuse a worktree under `.worktrees/` when**:
  - The task file specifies a non-`main` branch (e.g. `Branch: stream/1-contracts`) **and** you are currently in the primary repo checkout on `main`:
  1. Ensure `.worktrees/` is ignored in `.gitignore` and check `git status` on `main`.
  2. Derive a directory slug from the branch name (replace `/` with `-`, e.g. `.worktrees/stream-1-contracts`).
  3. Create the worktree from `main` (or reuse if already present):
     ```bash
     git worktree add -b <branch> .worktrees/<slug> main
     ```
     *(If `<branch>` already exists locally, omit `-b <branch>` and pass `<branch>` instead of `main`.)*
  4. If the stream compiles Solidity contracts or touches `contracts/` (e.g. Stream 1, Stream 6A, Stream 6B), initialize the OpenZeppelin submodule inside the worktree:
     ```bash
     git submodule update --init
     ```
     *(Run with `Cwd` set to the absolute worktree path.)*
  5. Set `TARGET_DIR` to the absolute path `<repo_root>/.worktrees/<slug>`.

> **Important Tooling Rule**: Never use `cd` inside `run_command`. Always pass `Cwd: "<TARGET_DIR>"` (or `<TARGET_DIR>/backend`) to `run_command`, and always target file reads/edits at absolute paths under `TARGET_DIR`.

---

## 3. Iterative Task Execution & Incremental Commits

Work through the tasks in the assigned task file **one task (`Task X.Y`) at a time**:

1. **Enforce Path Ownership**:
   - Only create, edit, or delete files listed in the task file's **Owned Paths**, plus the assigned task file itself (`docs/tasks/<file>.md`).
   - Do **not** modify `backend/go.mod`, `backend/go.sum`, `backend/internal/domain/`, or another stream's directories unless explicitly listed in **Owned Paths**.
2. **Implement & Test the Task**:
   - Write both implementation code and unit tests appropriate for the task.
   - If `.sol` files or `//go:generate` directives changed, run artifact generation (`mise run generate` or `go generate ./...` in `<TARGET_DIR>/backend`).
   - Run targeted tests (`go test ./...` or `go test ./internal/<pkg>/...` with `Cwd: "<TARGET_DIR>/backend"`) and fix any failures before proceeding.
3. **Update Checklist & Commit Incrementally**:
   - Mark the completed item `- [x] **Task X.Y — ...**` in `<TARGET_DIR>/docs/tasks/<file>.md`.
   - Run `git status --short` in `TARGET_DIR` to verify no untracked build artifacts or out-of-scope files exist.
   - Stage and commit this task's work with a clear, concise message (e.g. `Stream 1 (Task 1.2): Implement CampaignImpactNFT contract.`) before starting the next task.

---

## 4. Pre-Completion Review & Alignment Audit

**Do not claim success immediately after checking off the last task.** Perform an explicit review pass across everything built:

1. **Diff & Scope Audit**:
   - For a stream branch, inspect `git status`, `git log --oneline main..HEAD`, `git diff --name-status main...HEAD`, and `git diff main...HEAD` (for `main` Phase 0 work, compare against the starting commit).
   - Confirm **every** changed path falls strictly within the task file's **Owned Paths** (plus the assigned task file itself). Revert any accidental touch outside owned paths.
2. **Spec-by-Spec Verification**:
   - Re-read `<TARGET_DIR>/docs/tasks/<file>.md` line by line alongside [DESIGN.md](../../docs/DESIGN.md) and [AGENTS.md](../../AGENTS.md).
   - Verify every requirement, edge case, error type, security/locking invariant (e.g. nonce mutex release before receipt polling, `NUMERIC(78,0)` precision, strict JSON validation), and test scenario is genuinely implemented — no TODO stubs or skipped requirements.
3. **Address Findings**:
   - If you spot any discrepancy, missing edge-case test, or code quality issue during review, fix it, re-run tests, and create an incremental follow-up commit.

---

## 5. Final Verification & Clean-Tree Gate

Only claim completion after **all** of the following checks succeed in `TARGET_DIR`:

1. Every task checkbox in `<TARGET_DIR>/docs/tasks/<file>.md` is marked `[x]`.
2. Every command and condition in the task file's **Exit Criteria** is executed and passes with zero errors.
3. `git status` in `TARGET_DIR` (and in `<repo_root>` if a worktree under `.worktrees/` was used) reports `nothing to commit, working tree clean` — **all** changes are committed.

In your final response, report:
- Branch name and checkout path (`TARGET_DIR`)
- List of incremental commits created (`git log --oneline`)
- Verification commands run and their results
- Summary of the pre-completion alignment review
