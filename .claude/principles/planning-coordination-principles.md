# Planning and coordination principles

These rules govern how work is split between agents and how it is brought back together.

1. Scope is fixed before work starts. A change to scope is a decision for the human owner and is escalated, not absorbed.
2. Work is planned in stages. Each stage ends in a state that runs and can be checked from a cold start.
3. Build a thin end-to-end path first and widen it afterwards. A tracer bullet finds integration problems while they are cheap.
4. Retire the largest risk first. The part whose feasibility is least certain is built before the parts that are known to work.
5. Contracts come before implementations. Once a boundary is pinned, both sides can be built in parallel.
6. Every to-do has one owner, a set of owned paths and done criteria that a command can prove.
7. Two to-dos run in parallel only when they share no owned paths.
8. A contract change goes to the contract owner first and to its consumers second, in that order.
9. An agent that needs a change outside its paths stops and reports. It does not make the change itself.
10. A stage is signed off only on evidence. The tester's gate run has passed, and the merged work has been compared with the scope, the contracts and the conventions.
11. A failed or skipped gate run blocks sign-off. Rework names the to-dos to redo and their owners.
12. Decisions and assumptions are written down where the next agent will read them. Nothing important lives only in a conversation.
13. Where the scope is silent, the simplest option is taken and recorded as an assumption.
14. Time is a constraint like any other. When the budget runs out, the plan cuts scope and says so. It does not cut verification.
