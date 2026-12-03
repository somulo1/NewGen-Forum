# 11. Rollout plan and open questions

## 11.1 Phases

| Phase | Weeks (indicative) | Delivers | Done when |
|---|---|---|---|
| **0. Decisions and access** | 1–2 | Answers to 11.2; servers and region chosen; first carrier trunk and test numbers; licensing route confirmed | Signed-off decisions list |
| **1. Engine and extensions** | 3–8 | Kamailio + rtpengine + Asterisk on dedicated servers (Docker Compose in development, the production layout in staging); `callcenter` skeleton with Hub token exchange; organisations' SIP domains; extensions and devices with per-device credentials; DIDs and simple inbound routes; outbound checks and fraud caps; call records; live events; the browser softphone in Hub | A person makes and receives a real phone call in Hub, on the browser, and it is recorded in the call history |
| **2. Phone app ringing** | 6–10 (overlaps) | Native call module in the Hub app (CallKit / ConnectionService), VoIP push, push wake-up at the edge (03 §3.6), and a new app build | The phone rings with the app closed and the screen locked, within 3 seconds |
| **3. Call centre** | 9–14 | Queues in `callcenter`, menus, hours and holidays, ring groups, transfer, park, conference, recording archive, voicemail, wrap-up and outcomes, supervision, wallboard | A pilot team runs a real queue for two weeks |
| **4. Integrations** | 12–18 | Connectors (generic REST, Hub Contact protocol, Hub people and tickets), caller card and verification, actions, routing decisions, public API, webhooks, the first profiles, and the first ready-made connector picked by customer demand | A pilot organisation's own system identifies callers and receives outcomes |
| **5. Outbound at scale** | 16–22 | Call-backs, campaigns (preview, then progressive), campaigns through the API, do-not-call, contact limits, reports in ClickHouse | A pilot campaign runs end to end from the company's own system |
| **6. Moving Yeastar customers** | 20+ | Side-by-side trunk with Yeastar, configuration importer, number porting process, desk phone provisioning (03 §3.7, §3.9) | First customer moved off Yeastar |
| **7. Hardening and scale** | ongoing | Load tests at 2× target peak, failure drills, a second region, audit chain checks, penetration test, data protection reviews | Go-live sign-off; then repeated each quarter |
| **Later** | — | SMS and WhatsApp, automated reminder calls (IVR campaigns), transcription and call summaries, quality scoring, workforce forecasting | — |

Every phase pilots with one team for two weeks before everyone gets it.

## 11.2 Decisions needed

**Platform**
1. Hosting for the engine and `callcenter`: which data centre or cloud in Nairobi, and which second region?
2. Licensing route in Kenya: our own Communications Authority licence, or carrying calls through a licensed partner at first?
3. Carriers: which ones, how many channels, and a second carrier for failover from day one?
4. Ready-made connectors: which systems do the first customers use (CRM, loan platform, helpdesk)? That decides the first ready-made connector.

**Per organisation (asked during onboarding, with profile defaults)**
5. Which profile or profiles, and which queues and teams?
6. Recording on or off, retention period, and what happens when a caller refuses recording?
7. Verification questions, and whether inbound calls need them.
8. Calling hours, contact limits and do-not-call sources.
9. Which public numbers for which teams, and which caller IDs people may use?
10. Who may listen to recordings and supervise calls?
11. Languages for menus and greetings (e.g. English and Swahili), and professional voice recordings.
12. Data region, DPIA owner and data protection officer sign-off.

**Product**
13. Pricing model: per extension, per minute, per organisation, or a mix? This shapes metering in `callcenter`.
14. Desk phones in phase 6 or earlier, and which brands first?
15. Will organisations bring their own carrier trunks ("bring your own carrier"), or use only ours?

## 11.3 Ideas worth planning for

- **Payment during the call:** an action that sends a mobile-money prompt (e.g. an M-Pesa STK push) through the company's payment system, so a promise to pay becomes a payment at once.
- **Satisfaction survey** after the call (press 1–5), sent back to the company as a webhook.
- **Speech analytics:** keywords such as "complaint", "fraud" or "lawyer" on transcripts flag calls for review.
- **Quality scoring:** supervisors score sample calls against a checklist; agents see their scores.
- **Workforce planning:** forecasting how many agents are needed per hour from call history.
- **Vulnerable contacts:** a flag from the connected system that stops collection or sales calls.
- **Complaints register** linked to calls, for regulators' statistics.
- **Training mode:** a new agent's calls are flagged for supervisor listening automatically.
- **Number reputation:** registering numbers with carriers so they are not shown as spam.
