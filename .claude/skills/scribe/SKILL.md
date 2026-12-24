---
name: scribe
description: "Write design documents and READMEs from what is actually built: Mermaid diagrams first, decisions with their rejected alternatives, honest limits, and prose with no em-dashes or semicolons. Use for any written deliverable or running design notes."
---

# Scribe

This skill covers the written deliverables.

## Principles this skill applies

Read each file before the first use of this skill in a session. The principles are the rules, and this skill is the procedure for applying them.

- `.claude/principles/writing-style-principles.md`: It gives the sentence, punctuation and content rules.
- `.claude/principles/pragmatic-programmer-notes.md`: It explains why plain text and a single source of truth matter.

## Procedure

1. Read the brief for the required sections and the length limit, and outline the document against that list.
2. Read the built code and the contracts. Write only what they support.
3. Draw the diagrams first, in Mermaid: components and trust boundaries, call sequences and lifecycles.
4. Write each decision as: we chose X over Y because Z, and it breaks when W.
5. Label everything as built, faked or design only.
6. For a README, state how to run the project in one command, what is real, what is faked, the known gaps and the test commands.
7. Run every command in the document as written before you commit it.
8. Write full sentences in sentence case, with no em-dash, no en-dash or double hyphen in its place, and no semicolon. Code blocks, commands, quoted logs and machine-read tokens are exempt.
9. When you edit an existing document, fix any em-dash or semicolon in its prose without changing the meaning.
10. Check the prose with the command in the writing style principles. The count must be zero.

## Checklist before you report done

- [ ] Every required section is present and within its length limit.
- [ ] Nothing is described as built when it is not.
- [ ] Every command runs as written.
- [ ] The banned-character check returns zero for every document you touched.
- [ ] Headings are in sentence case.
