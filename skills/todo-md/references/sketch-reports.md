# Sketch reports

Use a sketch report for an investigation snapshot: research, an experiment, a spike, a measurement, or a rejected alternative. It is evidence, not a specification.

Write Japanese reports under `docs/sketch/ja/` and English reports under `docs/sketch/`. Do not create parallel translations unless the repository requires them.

## File shape

Keep one topic per file. Follow the repository's filename convention; otherwise use `YYYY-MM-DD-<slug>.md` with the creation date. Do not rename a linked report.

Use sections for these six topics, translated into the repository's documentation language:

1. purpose and explicit non-goals;
2. current conclusion, including uncertainty;
3. reproduction inputs: versions, commits, commands, environment;
4. observations with units and baselines;
5. interpretation and rejected alternatives;
6. where remaining work was routed.

In Japanese repositories these are normally `目的`, `結論`, `方法`, `観測`, `解釈`, and `残っていること`.

## Routing results

Before ending the investigation:

1. copy actionable implementation work to `TODO.md`;
2. copy unresolved questions to the open-questions ledger;
3. when a decision is made, distill it into the repository's design or decision document and link back to the report as evidence;
4. leave the report as historical evidence.

Do not commit raw logs without a conclusion or reproduction inputs, and do not leave next actions only in the report.
