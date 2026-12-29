# Dialysis Session & Dialyzer-Reuse Log

Part of **Open MSME**, free and open-source tools for micro and small businesses in India and the Philippines: <https://sreenivas-sadhu-prabhakara.github.io/openmsme/>

## What it does

A local, offline tool for a haemodialysis centre:

- **Per-patient session log.** Each session records pre/post weight, UF goal, pre/post BP, heparin, session length, dialyzer, bundle volume and Kt/V. Kt/V is worked out from pre/post urea (Daugirdas II), or recorded as read off the machine. The log is append-only: a correction is a new entry that supersedes the old one, and a voiding is a marked entry. Nothing is edited or deleted.
- **Dialyzer reuse gate.** Each dialyzer is labelled for one patient. Before connecting it, *Check this dialyzer* gives OK or STOP. It stops for: a dialyzer labelled for a different patient; a use past your limit (counted from the log, not stored); a bundle volume below your threshold of baseline; a single-use (e.g. seropositive) patient; or a dialyzer that has been discarded. Saving a session runs the same gate. If a use that breaks the rules has already happened, it can only be saved as a **breach** with an account of what happened, and it stays marked for good.
- **Consumables draw-down.** Each session draws the kit you set (blood lines, needles, and so on), and a dialyzer can be taken from stock when labelled. Stock on hand is worked out by replaying receipts, issues, count corrections and the sessions that count. Figures below zero are shown as such.
- **Scheme billing.** You enter rates per session for PM-JAY, PMNDP, another state scheme or self-pay, each with an effective date, the list it was read from and that list's version date. The monthly claim summary prices each session at the rate in force on its date. It shows unpriced sessions and missing beneficiary numbers, and leaves the unpriced sessions out of the total. It can be printed or downloaded as CSV.

## Who it's for

Standalone and scheme-funded (PMNDP / PM-JAY) haemodialysis centres in India.

## The rules it implements

The tool has **no built-in limits, thresholds or rates**. Every figure starts empty and must be saved by the operator with its source. Labelling is refused until a reuse limit is set. The settings screen offers the published figures below; nothing applies until saved.

| Rule | What the tool does | Source | Checked |
|---|---|---|---|
| Dialyzer reuse: at most 5 times, or until 80% of bundle volume, whichever is earlier | Offers 5 **total uses counting the first**, and 80%. p. 14 says "re-used up to maximum of 5 times"; p. 46 says "used for not more than 05 times". The stricter reading is offered. | PMNDP Operational Guidelines, MoHFW, PDF created 16 Jul 2026, pp. 14, 46 — <https://nhsrcindia.org/sites/default/files/2026-07/Operational%20Guidelines%20for%20PMNDP.pdf> | Read 29 Dec 2026 |
| Reuse only for the same patient; each dialyzer labelled | Cross-patient use is a STOP | Same, p. 49 (and p. 46) | 29 Dec 2026 |
| No reuse for seropositive patients | A patient marked single-use gets a limit of 1 on every dialyzer, including ones already labelled | Same, pp. 22, 46 | 29 Dec 2026 |
| Total cell volume ≥ 80% of original | Same threshold; exactly 80% passes | ANSI/AAMI RD47 as cited in an FDA 510(k) (K970650) and CMS survey letter S&C-09-01 — <https://510k.innolitics.com/device/K970650>, <https://QSEP.cms.gov/data/2504/SCLetter09-01.pdf> | Secondary sources only, 29 Dec 2026 |
| Single-pool Kt/V | spKt/V = −ln(R − 0.008·t) + (4 − 3.5·R)·UF/W | Daugirdas JT, J Am Soc Nephrol 1993;4:1205–13 | From the formula as published; not re-searched |
| Adequacy floor | Offers 1.20 as the flag floor (target 1.4) | KDOQI Hemodialysis Adequacy 2015 update, Am J Kidney Dis 2015;66:884–930 — <https://pubmed.ncbi.nlm.nih.gov/26498416/> | From summaries, not the full text, 29 Dec 2026: **check current rules** |
| PM-JAY package rates | None shipped. Operator enters the state's own rate with its version date | HBP 2022 still the national list; states set their own rates (PIB, Jul 2026) — <https://pib.gov.in/PressReleasePage.aspx?PRID=2290623> | Catalog law check, 22 Dec 2026 |
| PMNDP payment | None shipped. PMNDP aims at free dialysis for BPL patients, subsidised for APL | PMNDP Operational Guidelines, p. 13 | 29 Dec 2026 |

A memo of 13 October 2026 proposed changing which PM-JAY packages are reserved for public hospitals from 1 December 2026. Whether it took effect is not confirmed, and the tool assumes nothing about it.

## Install and run

```sh
go build
./dialysis-session-dialyzer-reuse-log -addr 127.0.0.1:8080 -data ./centre-log.json
```

Open the printed address. Standard library only, Go 1.25+. Tests: `go test ./...`.

The data file holds patients' names, beneficiary numbers and clinical records. It is written with mode 0600, so only the computer account that runs the tool (and an administrator of that machine) can read it. Nothing is sent anywhere, and nothing identifying is written to the console or into exported file names (`claim-summary-<scheme>-<month>.csv`). Back the file up; a damaged, empty or unrelated file is refused at start-up rather than opened as an empty log.

## Scope and accuracy

- The claim summary is **this tool's own working layout**, not the PM-JAY TMS format or any state's claim form. Enter claims in the scheme's own system.
- Adding a rate that changes what already-recorded sessions are billed at names those sessions and months, and saves only on confirmation. There is no "claim submitted" lock on a month.
- No clinical ranges are judged (BP, weight gain, UF rate). The only flags are the Kt/V floor you set, a missing Kt/V, a post-weight above the pre-weight, and breaches. Input ranges only catch typing slips such as 724 kg.
- Kt/V uses floating-point maths and is rounded to two decimals; money is integer paise throughout.
- The log is append-only through the tool, but **not tamper-evident**: someone with access to the JSON file can edit it.
- One machine, one file: no sync between computers.
- Batch expiry and waste are out of scope. See the Open MSME [Batch & Near-Expiry Guardian](https://sreenivas-sadhu-prabhakara.github.io/batch-near-expiry-guardian/) and [Bio-Medical Waste Manifest Tracker](https://sreenivas-sadhu-prabhakara.github.io/bio-medical-waste-manifest-tracker/).
- It records and counts. It does not make a centre compliant with PMNDP, PM-JAY or any standard.

MIT licence.
