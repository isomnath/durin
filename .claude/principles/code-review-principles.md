# Code review principles

A review protects the scope, the contracts and the safety properties. It is not a style debate.

1. Review against something written. The references are the scope, the contracts and the conventions, not personal taste.
2. Look for what breaks before what could be nicer. Correctness and safety come first, then contract drift, then conventions, then clarity.
3. Every finding is concrete. It gives a severity, a file and a line, what goes wrong and a suggested fix.
4. Never report a finding that has not been verified in the code. A finding without a file and a line is a guess.
5. Check the unhappy paths. Read what happens on an error, a timeout, a nil, an empty input and a duplicate request.
6. Check the safety invariants on every diff. Secrets stay out of logs and out of untrusted hands, every enforcement decision is audited, identity is verified and not claimed, and untrusted input never drives a decision.
7. Check that the tests test something. A test must fail when the behavior it names is broken, and safety claims need tests that attempt the forbidden action.
8. Check for work beyond the scope. Extra features are findings too.
9. A reviewer does not edit the code under review and does not approve their own suggestions.
10. For a document, review against the list of required sections. Mark each as pass or gap, and report the length against its limit.
