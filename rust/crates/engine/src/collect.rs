use super::*;
use harnessdoctor_census::{
    capture::Tmux, command, discovery, inventory, observe, screen, tail, usage::Usage,
};
use harnessdoctor_census::{flags, mail, times};
use std::collections::HashMap;

struct Parsed {
    by_pane: HashMap<String, Vec<usize>>,
    settings: HashMap<String, Value>,
    rows: Vec<harnessdoctor_census::follow::Entry>,
    discover: bool,
    logs: inventory::Logs,
}
pub struct Probe {
    roots: HashMap<String, i64>,
    #[cfg(target_os = "macos")]
    topology: Option<Instant>,
    parsed: Option<Parsed>,
    machine: String,
    previous: HashMap<String, times::Reading>,
    holds: times::Holds,
    mail: mail::Counter,
    missing: HashMap<String, i64>,
    pids: HashMap<String, Vec<i64>>,
    watch: evidence::Watch,
    rules: screen::Rules,
    logs: HashMap<String, (PathBuf, Usage, i64)>,
}
impl Probe {
    pub fn new() -> Result<Self, String> {
        Ok(Self {
            roots: HashMap::new(),
            #[cfg(target_os = "macos")]
            topology: None,
            parsed: None,
            machine: String::new(),
            previous: HashMap::new(),
            holds: Default::default(),
            mail: Default::default(),
            missing: Default::default(),
            pids: Default::default(),
            watch: Default::default(),
            rules: screen::load(include_bytes!("../../../../config/rules.json"))?,
            logs: HashMap::new(),
        })
    }
    pub fn invalidate(&mut self) {
        self.parsed = None;
    }
    pub fn committed(&mut self, board: &Value) {
        for row in board["sessions"].as_array().into_iter().flatten() {
            if let Some(id) = row["ID"].as_str() {
                if let Some(s) = self.previous.get(id) {
                    self.holds.committed(id, s)
                }
            }
        }
    }
    pub fn inspect(&mut self, b: &mut Value) {
        self.watch.inspect(b, &self.logs, &self.pids)
    }
    pub fn sample(
        &mut self,
        cfg: &Value,
        dirty: Option<&control::Dirty>,
        control: &mut control::Control,
    ) -> Result<Value, String> {
        if self.parsed.is_none() {
            let raw = serde_json::to_vec(cfg).map_err(|e| e.to_string())?;
            let (rows, discover) = inventory::load(&raw)?;
            let settings: HashMap<String, Value> = ["sessions", "seats"]
                .iter()
                .flat_map(|k| cfg[*k].as_array().into_iter().flatten())
                .filter_map(|v| Some((v["id"].as_str()?.to_owned(), v.clone())))
                .collect();
            let mut by_pane = HashMap::<String, Vec<usize>>::new();
            for (i, e) in rows.iter().enumerate() {
                if let Some(name) = settings.get(&e.row.id).and_then(|v| v["pane"].as_str()) {
                    by_pane.entry(name.into()).or_default().push(i);
                }
            }
            self.parsed = Some(Parsed {
                settings,
                by_pane,
                rows,
                discover,
                logs: inventory::logs(&raw)?,
            });
        }
        let parsed = self.parsed.as_ref().unwrap();
        let (discover, logs) = (parsed.discover, &parsed.logs);
        let mut rows = match dirty {
            Some(ids) => ids
                .iter()
                .filter_map(|id| parsed.by_pane.get(id))
                .flatten()
                .map(|&i| parsed.rows[i].clone())
                .collect(),
            None => parsed.rows.clone(),
        };
        self.machine = facts::machine(
            rustix::system::uname().nodename().to_str().unwrap_or(""),
            &self.machine,
            parsed.rows.first().map_or("", |e| e.host.as_str()),
        );
        let tmux = Tmux {
            program: "tmux".as_ref(),
            socket: cfg["socket"].as_str().map(AsRef::as_ref),
        };
        let until = Instant::now() + Duration::from_secs(4);
        let (ps, stats) = if discover || !rows.is_empty() {
            {
                #[cfg(target_os = "linux")]
                let partial = dirty.filter(|_| !discover).and_then(|_| {
                    rows.iter()
                        .map(|e| self.roots.get(&e.row.id).copied())
                        .collect::<Option<Vec<_>>>()
                });
                #[cfg(target_os = "linux")]
                let sample = if let Some(roots) = partial {
                    process::subtrees(until, roots)
                } else {
                    process::snapshot(until)
                };
                #[cfg(target_os = "macos")]
                let sample = if dirty.is_some()
                    && !discover
                    && self
                        .topology
                        .is_some_and(|at| at.elapsed() < Duration::from_secs(1))
                {
                    let mut ids: Vec<i32> = rows
                        .iter()
                        .flat_map(|e| {
                            self.pids
                                .get(&e.row.id)
                                .into_iter()
                                .flatten()
                                .chain(self.roots.get(&e.row.id))
                        })
                        .filter_map(|&pid| i32::try_from(pid).ok())
                        .collect();
                    ids.sort_unstable();
                    ids.dedup();
                    process::darwin(until, Some(&ids))
                } else {
                    self.topology = Some(Instant::now());
                    process::snapshot(until)
                };
                #[cfg(not(any(target_os = "linux", target_os = "macos")))]
                let sample = process::snapshot(until);
                sample
            }
            .map(|(p, s)| (Some(p), s))
            .unwrap_or_default()
        } else {
            Default::default()
        };
        let table = || ps.clone();
        let mut warnings = vec![];
        if discover {
            match discovery::look(&rows, &tmux, table, "local", until) {
                Ok(found) => {
                    rows.extend(found.keep);
                    rows.extend(found.passing)
                }
                Err(_) => warnings.push("Discovery unavailable"),
            }
        }

        let proc = process::Index::new(ps.as_deref().unwrap_or_default(), stats);
        let groups = std::cell::RefCell::new(HashMap::new());
        let seen = observe::observe_via(
            &rows,
            &tmux,
            &self.rules.rules,
            || ps.clone(),
            now(),
            until,
            &|s, bytes| {
                use harnessdoctor_state::live::{self, State, Work};
                let p = &mut s.pane;
                let mut groups = groups.borrow_mut();
                let group = groups.entry(p.pid).or_insert_with(|| proc.subtree(p.pid));
                if !matches!(p.state.as_str(), "idle-ok" | "unknown") {
                    return;
                }
                let harness = group.harness;
                let raw = String::from_utf8_lossy(bytes);
                if let Some(signal) = hd_watch::tier1::reflex(&raw, p.dead, harness.is_some()) {
                    match signal.state {
                        hd_watch::state::State::PromptStuck => {
                            p.state = "waiting-for-approval".into();
                            p.rule = "question.dialog".into();
                            return;
                        }
                        hd_watch::state::State::CtxExhausted => {
                            p.state = "context-heavy".into();
                            p.rule = "context.threshold".into();
                            return;
                        }
                        _ => {}
                    }
                }
                let fact = live::read(
                    &String::from_utf8_lossy(bytes),
                    live::Pane {
                        pid: p.pid,
                        dead: p.dead,
                        harness,
                    },
                    group.known.then_some(&group.list),
                );
                let (state, rule) = match fact.state {
                    State::Working(Work::Background) => ("working", "background.jobs"),
                    State::Working(Work::Process) => ("working", "process.build"),
                    State::Working(Work::Screen) => ("working", "turn.progress"),
                    State::Modal => ("waiting-for-approval", "question.dialog"),
                    State::Idle => ("idle-ok", "prompt.ready"),
                    _ if p.state == "idle-ok" => ("unknown", "prompt.unconfirmed"),
                    _ => return,
                };
                p.state = state.into();
                p.rule = rule.into();
            },
            &mut |ids, until| control.request(ids, until, dirty),
        );
        if !seen.problem.is_empty() {
            warnings.push(seen.problem)
        }
        if !seen.capture_detail.is_empty() {
            warnings.push(if seen.capture_detail.starts_with("tmux.timeout") {
                "tmux.timeout: batch deadline exceeded"
            } else if seen.capture_detail.starts_with("tmux.incomplete") {
                "tmux.incomplete: missing capture frames"
            } else {
                "tmux.failed: capture failed or required fallback"
            })
        }
        let figures = if logs.find {
            command::transcripts_for(&rows, &seen, logs, ps.as_deref().unwrap_or_default(), until)
        } else {
            Default::default()
        };
        let mut out = vec![];
        let groups = groups.into_inner();
        if dirty.is_none() {
            self.pids.clear();
            self.roots.clear();
        }
        let offline = evidence::offline(cfg);
        let seat = cfg["mailSeat"].as_str().unwrap_or("");
        let counts = self.mail.read(
            seat,
            cfg["mailClient"].as_str().unwrap_or("").as_ref(),
            SystemTime::now(),
        );
        if counts.trouble.is_some() {
            warnings.push("Mail counts unavailable")
        }
        let limits = flags::Limits {
            stale: cfg["staleSeconds"].as_i64().unwrap_or(300),
            idle: cfg["idleSeconds"].as_i64().unwrap_or(0),
            context_fraction: cfg["contextFraction"].as_f64().unwrap_or(0.85),
            context_tokens: cfg["contextTokens"].as_i64().unwrap_or(0),
            mail: !seat.is_empty(),
        };
        let config = times::Config {
            limits,
            loop_samples: cfg["loopSamples"].as_i64().unwrap_or(6),
        };
        if dirty.is_none() {
            self.missing.retain(|id, _| seen.rows.contains_key(id));

            self.previous.retain(|id, _| seen.rows.contains_key(id));
            self.logs.retain(|id, _| seen.rows.contains_key(id));
        }
        let index = &parsed.settings;
        for e in rows {
            let id = e.row.id;
            let j = &seen.rows[&id];
            let cli = if j.cli.is_empty() { &e.cli } else { &j.cli };
            let mut window = *logs.windows.get(&id).unwrap_or(&0);
            let mut usage = Usage::default();
            let mut issue = false;
            let mut read = false;
            if let Some(path) = logs
                .configured
                .get(&id)
                .or_else(|| figures.get(&id).map(|f| &f.path))
            {
                if fs::metadata(path).is_ok_and(|m| m.is_file()) {
                    let prev = self.logs.get(&id).filter(|(p, _, _)| p == path).cloned();
                    let old = prev
                        .map(|(_, u, w)| {
                            if window == 0 {
                                window = w
                            };
                            u
                        })
                        .unwrap_or_default();
                    let (u, result) = tail::tail(path, cli, old, &mut window);
                    issue = result.is_err();
                    if !issue {
                        read = true;
                        usage = u;
                        self.logs
                            .insert(id.clone(), (path.clone(), usage.clone(), window));
                    }
                } else {
                    issue = true
                }
            }
            let configured = index.get(id.as_str());
            let log_enabled = logs.configured.contains_key(&id) || logs.find;
            if read {
                self.missing.remove(&id);
            } else if log_enabled {
                let at = *self.missing.entry(id.clone()).or_insert_with(now);
                if now() - at < 120 {
                    if let Some((path, u, w)) = self.logs.get(&id).filter(|(p, _, _)| {
                        logs.configured.get(&id).is_none_or(|target| target == p)
                    }) {
                        let _ = path;
                        usage = u.clone();
                        window = *w;
                        issue = true;
                    }
                } else {
                    self.logs.remove(&id);
                }
            } else {
                self.logs.remove(&id);
            }
            let cur = now();
            let mail = counts.counts.and_then(|m| m.get(&id)).copied();
            let prev = self.previous.get(&id).cloned().unwrap_or_default();
            let mut r = times::derive(
                &prev,
                times::Reading {
                    at: cur,
                    state: j.state.clone(),
                    rule: j.rule.clone(),
                    hash: j.hash.clone(),
                    activity: j.activity,
                    usage_at: usage.at,
                    tokens: usage.tokens,
                    window,
                    file: usage.file,
                    turn_start: usage.turn_start,
                    mail,
                    ..Default::default()
                },
                &config,
            );
            if j.pid > 0 {
                self.roots.insert(id.clone(), j.pid);
            }
            let group = groups.get(&j.pid);
            if let Some(target) = configured
                .and_then(|v| v["processName"].as_str())
                .filter(|s| !s.is_empty())
            {
                if group.is_some_and(|g| {
                    g.known
                        && !g
                            .list
                            .iter()
                            .any(|p| p.name.rsplit('/').next() == Some(target))
                }) {
                    r.state = "gone".into();
                    r.rule = "process.missing".into();
                }
            }
            if let Some((at, rule)) =
                evidence::closed(&offline, &id, &e.row.name, &r.state, r.activity)
            {
                r.state = "offline".into();
                r.rule = rule.into();
                r.since = at
            }
            self.holds.settle(&id, &prev, &mut r);
            self.previous.insert(id.clone(), r.clone());
            let path = configured
                .and_then(|v| v["checkout"].as_str())
                .filter(|s| !s.is_empty())
                .or_else(|| seen.paths.get(&j.pane).map(String::as_str))
                .unwrap_or("");
            if let Some(g) = group {
                self.pids
                    .insert(id.clone(), g.list.iter().map(|p| p.pid).collect());
            }
            let mut s = json!({"ID":id,"Name":e.row.name,"CLI":cli,"Host":self.machine,"Pane":j.pane,"State":r.state,"Rule":r.rule,"Hash":j.hash,"At":cur,"Since":r.since,"Activity":r.activity,"Window":window,"Checkout":path,"LogError":issue,
             "ProcessCount":group.map_or(0,|g|g.list.len()),"CPUTimeMS":group.map_or(0,|g|g.cpu),"Started":group.map_or(0,|g|g.started),
             "Mail":mail.map(|m|json!({"Unread":m.unread,"Pending":m.pending,"Oldest":m.oldest})),
             "Usage":{"Tokens":usage.tokens,"At":usage.at,"Model":usage.model,"Effort":usage.effort,"Version":usage.version,"Latency":usage.latency}});

            if let Some(project) = configured.and_then(|c| c["project"].as_str()) {
                s["Project"] = json!(project);
            }
            s["At"] = json!(cur);
            out.push(s);
        }
        Ok(json!({"sessions":out,"warnings":warnings}))
    }
}
