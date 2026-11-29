---
name: spec-coherence-check
description: Self-review a drafted spec, design proposal, or implementation plan for contradictions, scope creep, terminology drift, missing requirements, and misalignment with its stated goal before presenting it.
---

# Spec Coherence Check

Run this before presenting a spec, design options, implementation plan, or proposal that reorganizes code ownership. The review may edit the draft being checked; it must not change implementation files.

## Review

1. **Requirements, not tasks.** The spec must state the requirements it serves — the observable outcomes, constraints, and the reasons behind them — before any steps. A spec that is only a sequence of tasks is a failure: when the plan breaks, the task list cannot say why it was written, and the reasoning that produced it dies with the drafting conversation. Every step must trace back to a stated requirement; any step that cannot is either unjustified work or evidence of an unstated requirement. Write the requirement down; never leave it implicit in the choice of steps.
2. **Contradictions.** Compare every stated rule, step, example, and acceptance condition. Flag places where two statements require different behavior, where prose and examples disagree, or where a promised invariant is violated later in the same document.
3. **Goal alignment.** Re-read the user's request and the spec's opening goal. Every major decision must advance that goal; call out work that serves a different goal, preserves a surface the goal retires, or solves a hypothetical case nobody asked about.
4. **Scope proportionality.** Compare the proposed blast radius to the behavior change. A broad change can be correct, but the spec must explain why each affected boundary needs to move. Flag parallel mechanisms, broad renames, or wrapper layers that are not required by the goal.
5. **Terminology.** List the domain terms the spec introduces or relies on. Check them against code, existing docs, and this repo's established names. Introduce a new term only with a definition; otherwise use the codebase's vocabulary.
6. **Cross-surface consistency.** If the proposal affects multiple screens, platforms, save paths, or data views, verify equivalent behavior is specified for each. Divergence is allowed only when the spec names it and explains why.
7. **State and ownership.** For changed state, persistence, audio routing, progression data, or analytics events, identify the single owner responsible for each value and its mutation. Flag shared mutation responsibility or save/broadcast paths that can diverge.
8. **Verification fit.** Check that acceptance conditions are observable and testable through this repo's gates. A claim that cannot be exercised or asserted is a design gap, not verification.
9. **Narrative scan.** Flag every sentence about how the design was arrived at: discovery sequence, conversation history, alternatives the drafting agent considered, or phrases such as "we realized," "after discussing," "originally," and "as we explored." Replace them with the resulting rule and, when it matters, the trade-off that still justifies it. The spec describes the design, not the process of drafting it.

## Resolve

Fix incoherence in the draft before presenting it. When a tension is genuine rather than accidental, make the trade-off explicit in the spec; do not hide it behind vague wording.

Re-read the revised draft once. Report the remaining verdict as **coherent** or list each unresolved issue with its location and the decision needed to resolve it. Do not present a draft with a known unresolved contradiction as finished.
