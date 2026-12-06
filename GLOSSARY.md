# Release Operations

Media and streaming content operations domain for evaluating whether **Titles** are ready to launch across streaming **Territories** by combining content and licensing records with viewer engagement signals.

## Language

**Release Inquiry**:
A question submitted by an operator asking whether one or more **Titles** are ready to launch in specific **Territories** or how candidate launches compare.
_Avoid_: Prompt, chat, job, task

**Release Agent**:
The autonomous analyst that investigates a **Release Inquiry** by consulting content, rights, and audience data and returning a launch-readiness recommendation.
_Avoid_: Bot, assistant, orchestrator

**Title**:
A film or series in the streaming catalog.
_Avoid_: Movie, show, item, content

**Territory**:
A geographic streaming market where a **Title** may be released, identified by a market code such as `US`, `DE`, `JP`, or `BR`.
_Avoid_: Region, market, country

**Master Asset**:
The localized video, audio, and subtitle delivery package required to publish a **Title** in a **Territory**.
_Avoid_: File, encode, media

**Rights Clearance**:
The legal status determining whether a **Title** is cleared, pending approval, or blocked by an exclusivity holdback in a **Territory**.
_Avoid_: License, permission

**Audience Demand**:
Viewer interest and engagement signals—such as watchlist additions, trailer completion, and demand score—measured for a **Title** in a **Territory**.
_Avoid_: Telemetry, metrics, analytics

**Comparable Performance**:
Opening-week viewership benchmarks from previously released **Titles** in the same genre and **Territory**, used to project demand or prioritize launches.
_Avoid_: Comps, baseline, forecast

**Release Schedule**:
A planned launch commitment assigning a **Title** to one or more **Territories** on a target release date, created only after **Release Approval**.
_Avoid_: Launch plan, booking, deployment

**Release Approval**:
An operator's explicit sign-off or rejection of a proposed **Release Schedule** before the **Release Agent** commits it.
_Avoid_: Confirmation, sign-off, gate

**Release Brief**:
The final launch-readiness recommendation and resulting **Release Schedule** status produced by the **Release Agent** to close a **Release Inquiry**.
_Avoid_: Report, response, summary
