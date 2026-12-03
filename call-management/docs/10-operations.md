# 10. Operations: deploy, scale, monitor, recover

## 10.1 Where things run

The call service and the call engine run on **their own servers**, separate from where Hub's web app and API are hosted. Calls need fixed public IP addresses, large UDP port ranges, kernel-level audio forwarding and low, steady latency. Those decide the hosting; no general app platform's limits apply here.

| Component | Where | Notes |
|---|---|---|
| Kamailio (SIP edge) | Dedicated VMs or bare metal with fixed public IPs, ≥ 2 per region | DNS SRV and a floating or anycast IP, so devices and carriers always reach a live node |
| rtpengine | Dedicated VMs or bare metal with public IPs, ≥ 2 per region | Kernel forwarding module; port range 20000–40000 open |
| Asterisk pool | Private network, ≥ 2 per region | Never public; only Kamailio, rtpengine and callcenter reach them |
| coturn (TURN) | Public IPs, next to rtpengine | For devices behind strict firewalls |
| callcenter | Containers (Kubernetes or Nomad) on a private network, ≥ 3 replicas | Public only through the API load balancer (HTTPS/WSS) |
| Postgres | High-availability cluster (primary + synchronous replica + async replica) | Separate from Hub's database |
| Redis | Cluster or sentinel set, 3+ nodes | Live state, queues, caches, leases |
| NATS JetStream | 3-node cluster per region | Event stream |
| ClickHouse | 2+ replicas | Reports |
| Object storage | S3-compatible, in the region the organisation needs | Recordings, voicemails |

**Region:** close to the callers and the carriers, so audio stays local. For East Africa that means a Nairobi data centre, with carrier cross-connects where possible. A second region adds failover and serves other markets. An organisation's recordings and records stay in the region it chooses.

Hub (wherever it is hosted) talks to `callcenter` only over HTTPS, and Hub's backend signs the tokens `callcenter` trusts (2 §2.5). Neither depends on the other being on the same platform.

## 10.2 Sizing

**What "millions" means.** One million calls a day averages about 12 new calls per second, with peaks around 100 per second. At about 3 minutes per call, that is roughly 2,000 calls at once on average and about 10,000 at peak.

| Part | Rough capacity per node | For 10,000 calls at once (peak of ~1M calls/day) |
|---|---|---|
| Kamailio | Thousands of new calls per second; hundreds of thousands of registrations | 2–4 nodes (for redundancy more than load) |
| rtpengine | ~5,000+ relayed calls without transcoding (kernel forwarding); far fewer when transcoding | 4–6 nodes |
| Asterisk | ~500–1,000 calls with recording, depending on CPU and codecs | 12–20 nodes |
| callcenter | Thousands of API requests and events per second per replica | 4–8 replicas |
| Postgres | Writes ~15 events per call → ~200 writes/second at peak, easily handled with batching | 1 primary + replicas |
| Trunks / carrier channels | — | ≥ peak outbound + inbound + waiting callers, spread over 2+ carriers |
| Bandwidth | ~100 kbps per call per direction | ~1 Gbps each way at the media nodes for 10,000 calls |
| Recording storage | ~1 MB per minute (Opus or MP3) | ~3 TB per month at 1M calls/day of 3 minutes |

Every figure above is checked with load tests before go-live (10.7), and capacity is added by adding nodes (3 §3.8). The same layout runs a 50-agent organisation on the smallest node counts, and grows without a redesign.

**Codecs and transcoding.** WebRTC devices use Opus; most carriers use G.711. Transcoding is the most CPU-hungry work, so it is done once, on rtpengine or Asterisk, and the nodes doing it are sized for it. Desk phones and carriers that both speak G.711 are relayed without transcoding.

## 10.3 Deployment

- Everything is defined as code: container images, Ansible or Terraform for the media servers, Helm charts or Nomad jobs for `callcenter`.
- **callcenter** ships as one Go binary in a minimal container (distroless), built reproducibly, signed, and scanned for vulnerabilities in CI.
- **Rolling updates without dropping calls:**
  - An Asterisk node is *drained*: Kamailio sends it no new calls, existing calls finish, then it is updated.
  - Kamailio and rtpengine nodes are updated one at a time behind DNS SRV and the floating IP.
  - `callcenter` replicas roll one by one; ARI connections move to another replica.
- **Environments:**
  - Development: the full engine on one machine with Docker Compose, plus a test carrier.
  - Staging: the same topology as production at minimum size, a test trunk and test numbers.
  - Production.
  - No real contact data outside production. Staging calls go only to staff phones on an allow-list.

## 10.4 Monitoring

Metrics in Prometheus format, dashboards in Grafana, traces with OpenTelemetry. Logs are JSON with the call ID on every line, so one call can be traced from carrier to agent.

| Signal | Alert when |
|---|---|
| Registered devices vs expected | Sudden drop (a network or edge problem) |
| New calls per second, failed calls (SIP 4xx/5xx from carriers) | Failure rate > 5% in 10 minutes, per carrier |
| Post-dial delay (dial → ringing) | p95 > 3 s |
| Audio quality (MOS from devices and rtpengine) | Average < 3.5 for a carrier, a region or an organisation |
| Engine event lag (engine → callcenter processed) | > 1 s for 1 minute |
| ARI connections | Any node without an owning replica for > 10 s |
| Connector latency / errors, per organisation | p95 > 500 ms / errors > 5% |
| Trunk and channel use | > 80% |
| Toll-fraud signals | Spend or destination anomalies (09 §9.7) |
| Recording archive backlog | > 1,000 files, or the oldest > 15 minutes |
| Webhook backlog | Oldest undelivered > 15 minutes |
| Audit chain check | Any break |

## 10.5 What fails and what happens

| Failure | Effect on callers | Effect on agents | Recovery |
|---|---|---|---|
| One Kamailio node | None noticeable; devices re-register to the other node | Possibly a few seconds of re-registration | Automatic, through DNS SRV and the floating IP |
| One rtpengine node | Calls on it lose audio | Those agents redial | New calls go to other nodes; a call can be re-anchored on a healthy node if the call is still up |
| One Asterisk node | Calls on it drop | Those agents redial; waiting callers on other nodes are unaffected | Kamailio skips the node; queues live in callcenter (3 §3.3) |
| A callcenter replica | None | Live screens reconnect within seconds | Another replica takes its ARI connections and rebuilds state |
| Postgres primary | None for calls in progress; new call rows buffered from the stream | Brief delay in history | Automatic failover to the synchronous replica |
| Redis node | Brief; state rebuilt from ARI and Postgres | Brief | Automatic failover |
| A carrier | Calls on its trunks fail | — | Outbound fails over to the next carrier; DIDs are set up to fail over at the carrier |
| A connected system | None | No caller details from it | Circuit breaker; nothing lost |
| A whole region | Calls in that region drop | Devices re-register in the second region | DNS fails over; numbers re-route at the carriers |

## 10.6 Backups and disaster recovery

- Postgres: continuous WAL archiving plus nightly full backups, kept 35 days. A restore is tested monthly.
- Recordings: object storage with versioning and a copy in a second region (where the organisation's data rules allow).
- Engine configuration: generated from code and `callcenter`'s database, so it is rebuilt, not backed up.
- Targets:
  - Calls keep working through the failure of any single node.
  - After a region failure: service back within 1 hour (RTO), at most 5 minutes of records lost (RPO).

## 10.7 Load and failure testing

- **Load tests before go-live** and before each capacity change. A SIP traffic generator (SIPp) places and receives calls with audio, at 2× the expected peak.
- **Failure drills every quarter.** Kill nodes, a carrier, Redis and Postgres primaries during load, and check the results in 10.5.
- **Soak tests.** 24 hours at average load, to catch memory or file leaks.

## 10.8 Dependency policy (current and maintained only)

- Every dependency is pinned to its **newest stable release** when it is added. Engine components use their newest stable or LTS release.
- Nothing deprecated, archived or unmaintained is used. Where no maintained library exists, the protocol is spoken directly with Go's standard library (as with ARI, which is HTTPS and WebSocket).
- Automated dependency updates (Renovate or Dependabot) open pull requests weekly. They merge only after the full test suite and a staging load test pass.
- `govulncheck` and container image scanning run on every build. A critical vulnerability is patched within 72 hours.
- Engine components get security updates within a week, using the rolling update process in 10.3.
