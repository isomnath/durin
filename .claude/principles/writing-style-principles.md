# Writing style principles

These rules apply to every document in the repository: design documents, READMEs, agent files, skills, principles and commit messages.

## Sentences and punctuation

1. Write full sentences. Do not write fragments or telegraphic notes, including in list items and acceptance criteria.
2. Use sentence case for headings and labels. Capitalize the first word and proper nouns only.
3. Never use an em-dash. Do not use an en-dash or a double hyphen in its place. Use a full stop, a comma, a colon or a list.
4. Never use a semicolon. Split the sentence in two, or join the clauses with a comma and a conjunction.
5. Code blocks, commands, quoted logs and machine-read tokens are exempt from the punctuation rules.

## Content

6. Lead with the decision or the result. The reasoning follows it.
7. Write each decision in this form: we chose X over Y because Z, and it breaks when W.
8. Say what is built, what is faked and what is design only, and never blur the three.
9. State assumptions as assumptions. State limits and known gaps plainly.
10. Prefer a diagram or a table to a paragraph when the content has structure. Draw diagrams in Mermaid so that they live in the text.
11. Use one term for one thing throughout a document.
12. Every command in a document has been run as written.
13. Respect length limits. Cut words before cutting diagrams.

## Checking

14. Before a document is reported as done, check its prose for the banned characters with this command. The count must be zero.

```bash
awk '/^```/{f=!f;next} !f' FILE | grep -c '—\|–\|;'
```
