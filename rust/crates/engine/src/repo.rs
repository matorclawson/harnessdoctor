use super::*;
use harnessdoctor_census::command::bounded;
use std::collections::BTreeSet;
use std::process::Command;

fn git(root: &Path, args: &[&str]) -> Option<String> {
    let mut c = Command::new("git");
    for (k, _) in std::env::vars_os() {
        if k.to_string_lossy().starts_with("GIT_") {
            c.env_remove(k);
        }
    }
    c.env("GIT_OPTIONAL_LOCKS", "0")
        .env("GIT_TERMINAL_PROMPT", "0")
        .env("GIT_NO_LAZY_FETCH", "1")
        .arg("-C")
        .arg(root)
        .args([
            "-c",
            "core.fsmonitor=false",
            "-c",
            "core.hooksPath=/dev/null",
            "--no-pager",
        ])
        .args(args);
    String::from_utf8(bounded(&mut c, Instant::now() + Duration::from_secs(3))?).ok()
}
fn inspect(path: &Path, checks: &Value) -> Option<Value> {
    let raw = git(path, &["worktree", "list", "--porcelain", "-z"])?;
    let mut trees = vec![];
    for tree in raw.split("\0\0").filter(|t| !t.is_empty()) {
        let mut fields = tree.split('\0');
        let dir = fields.next()?.strip_prefix("worktree ")?;
        let mut branch = "(detached)";
        let mut head = "";
        for field in fields {
            if let Some(v) = field.strip_prefix("HEAD ") {
                head = v
            }
            if let Some(v) = field.strip_prefix("branch refs/heads/") {
                branch = v
            }
            if field == "bare" {
                branch = "(bare)"
            }
        }
        let check = &checks[dir];
        trees.push(json!({"path":dir,"branch":branch,"head":head,"changed":check["count"],"checked":check["at"]}));
    }
    let base = git(path, &["symbolic-ref", "-q", "refs/remotes/origin/HEAD"])
        .map(|s| s.trim().to_string())
        .unwrap_or_else(|| "refs/remotes/origin/main".into());
    let merged = git(
        path,
        &[
            "for-each-ref",
            "--format=%(refname:short)",
            &format!("--merged={base}"),
            "refs/heads",
        ],
    )
    .map(|v| v.lines().map(str::to_owned).collect::<BTreeSet<_>>());
    let refs = git(
        path,
        &[
            "for-each-ref",
            "--format=%(refname:short)%09%(objectname)%09%(upstream:track)%09%(upstream)%09%(committerdate:unix)",
            "refs/heads",
        ],
    )?;
    let mut branches: Vec<_> = refs
        .lines()
        .filter_map(|l| {
            let mut f = l.split('\t');
            let name=f.next()?;let head=f.next()?;let track=f.next()?;let upstream=f.next()?;
            let ahead=if upstream.is_empty()||track.contains("gone"){None}else if let Some((_,n))=track.split_once("ahead "){n.split(|c:char|!c.is_ascii_digit()).next()?.parse::<u64>().ok()}else{Some(0)};
            Some(json!({"name":name,"head":head,"tracking":track,"merged":merged.as_ref().map(|v|v.contains(name)),"ahead":ahead,"time":f.next()?.parse::<i64>().ok()}))
        })
        .collect();
    let graph = git(
        path,
        &[
            "rev-list",
            "--parents",
            "--max-count=50001",
            "--branches",
            "--not",
            "--remotes",
            "--",
        ],
    );
    let tips = branches
        .iter()
        .filter_map(|b| b["head"].as_str())
        .collect::<Vec<_>>();
    let counts = graph.as_deref().and_then(|s| summary::reachable(s, &tips));
    for b in &mut branches {
        b["unpushed"] = json!(counts.as_ref().and_then(|m| m.get(b["head"].as_str()?)))
    }
    let shallow = git(path, &["rev-parse", "--is-shallow-repository"]).map(|s| s.trim() == "true");
    let base = if merged.is_some() {
        base.trim_start_matches("refs/remotes/")
    } else {
        ""
    };
    Some(
        json!({"base":base,"shallow":shallow,"partial":counts.is_none(),"path":path,"trees":trees,"branches":branches,"at":now()}),
    )
}
fn roots(cfg: &Value) -> BTreeSet<PathBuf> {
    let mut roots = BTreeSet::new();
    for key in ["repositories", "repositoryRoots", "RepositoryRoots"] {
        for s in cfg[key]
            .as_array()
            .into_iter()
            .flatten()
            .filter_map(Value::as_str)
        {
            let root = fs::canonicalize(s).unwrap_or_else(|_| s.into());
            if key == "repositories" || root.join(".git").exists() {
                roots.insert(root);
                continue;
            }
            if let Ok(children) = fs::read_dir(&root) {
                for child in children.flatten() {
                    if child.file_type().is_ok_and(|t| t.is_dir())
                        && child.path().join(".git").exists()
                    {
                        roots.insert(child.path());
                    }
                }
            } else {
                roots.insert(root);
            }
        }
    }
    roots
}
fn read_one(path: &Path, cfg: &Value) -> Value {
    let mut r = inspect(path, &cfg["workingTreeChecks"]).unwrap_or_else(
        || json!({"path":path,"error":"Git unavailable","trees":[],"branches":[],"at":now()}),
    );
    let rows = cfg["sessions"]
        .as_array()
        .or_else(|| cfg["seats"].as_array())
        .map_or(&[][..], Vec::as_slice);
    let mut owners = BTreeSet::new();
    for tree in r["trees"].as_array().into_iter().flatten() {
        if let Some(id) = summary::named(tree["path"].as_str().unwrap_or(""), rows) {
            owners.insert(id);
        }
    }
    if let Some(root) = path.to_str() {
        if let Some(slug) = cfg["github"]["repositories"]
            .get(root)
            .and_then(Value::as_str)
        {
            r["slug"] = json!(slug);
        }
        for seat in summary::chart(&cfg["chart"], rows) {
            if seat["folder"]
                .as_str()
                .is_some_and(|folder| Path::new(folder).starts_with(path))
            {
                owners.insert(seat["id"].as_str().unwrap().to_owned());
            }
        }
    }
    r["owners"] = json!(owners);
    r
}
pub fn scan(cfg: &Value) -> Vec<Value> {
    if cfg["scanRepositories"] != true {
        return vec![];
    }
    roots(cfg).iter().map(|p| read_one(p, cfg)).collect()
}
#[derive(Default)]
pub struct Links(std::collections::HashMap<PathBuf, (Value, Value, Value)>);
impl Links {
    pub fn rebuild(&mut self, v: &Value) {
        self.0.clear();
        for repo in v["repositories"].as_array().into_iter().flatten() {
            for tree in repo["trees"].as_array().into_iter().flatten() {
                if let Some(dir) = tree["path"].as_str().filter(|s| !s.is_empty()) {
                    self.0.insert(
                        dir.into(),
                        (
                            repo["path"].clone(),
                            tree["branch"].clone(),
                            tree["head"].clone(),
                        ),
                    );
                }
            }
        }
    }
    pub fn apply(&self, v: &mut Value) {
        for row in v["sessions"].as_array_mut().into_iter().flatten() {
            let path = Path::new(row["Checkout"].as_str().unwrap_or(""));
            if let Some((dir, (r, b, h))) = path.ancestors().find_map(|a| self.0.get_key_value(a)) {
                row["Repository"] = r.clone();
                row["Branch"] = b.clone();
                row["Head"] = h.clone();
                row["Worktree"] = json!(dir);
            }
        }
    }
}

#[test]
fn nested_links() {
    let mut v = json!({"repositories":[{"path":"r","trees":[{"path":"/a"},{"path":"/a/b"}]}],
        "sessions":[{"Checkout":"/a/b/c"},{"Checkout":"/a/bc"},{"Checkout":"/ab"}]});
    let mut links = Links::default();
    links.rebuild(&v);
    links.apply(&mut v);
    assert_eq!(v["sessions"][0]["Worktree"], "/a/b");
    assert_eq!(v["sessions"][1]["Worktree"], "/a");
    assert!(v["sessions"][2]["Repository"].is_null());
}
fn setting(cfg: &mut Value, enabled: bool, grant: bool) {
    cfg["scanRepositories"] = json!(enabled);
    cfg["sharePaths"] = json!(enabled && grant);
    if !enabled {
        cfg["workingTreeChecks"] = json!({});
    }
}
pub fn command(path: &Path, action: &str) -> ResultHD<()> {
    let _guard = lock(path)?;
    let mut cfg = config(path)?;
    match action {
        "on" => setting(&mut cfg, true, false),
        "off" => setting(&mut cfg, false, false),
        "share-paths" if cfg["scanRepositories"] == true => setting(&mut cfg, true, true),
        "check" if cfg["scanRepositories"] == true => {
            let cwd = env::current_dir()?;
            let root =
                git(&cwd, &["rev-parse", "--show-toplevel"]).ok_or("outside a working tree")?;
            let p = root.trim_end();
            let checks = &mut cfg["workingTreeChecks"];
            if checks[p]["at"].as_i64().is_some_and(|n| now() - n < 300) {
                return Err("already checked within five minutes".into());
            }
            let output = git(
                Path::new(p),
                &["status", "--porcelain=v1", "--ignore-submodules=all"],
            )
            .ok_or("git status failed")?;
            checks[p] = json!({"count":output.lines().count(),"at":now()});
        }
        _ => return Err("use repositories on before check or share-paths".into()),
    }
    atomic(path, &serde_json::to_vec_pretty(&cfg)?)?;
    println!(
        "{}",
        json!({"scanning":cfg["scanRepositories"],"sharePaths":cfg["sharePaths"]})
    );
    Ok(())
}
#[derive(Default)]
pub struct Inventory {
    rows: Mutex<Vec<Value>>,
    version: std::sync::atomic::AtomicU64,
}
impl Inventory {
    pub fn generation(&self) -> u64 {
        self.version.load(std::sync::atomic::Ordering::Acquire)
    }
    pub fn read(&self) -> Vec<Value> {
        self.rows.lock().unwrap().clone()
    }
    fn replace(&self, next: Vec<Value>) {
        let mut old = self.rows.lock().unwrap();
        if *old != next {
            *old = next;
            self.version
                .fetch_add(1, std::sync::atomic::Ordering::Release);
        }
    }
}
pub fn worker(cfg: Arc<Mutex<Value>>, output: Arc<Inventory>) {
    use notify::{RecursiveMode::*, Watcher};
    use std::collections::BTreeMap;
    let mut known = Value::Null;
    let (tx, rx) = std::sync::mpsc::sync_channel(1024);
    let mut watches = Vec::new();
    let mut cache = BTreeMap::new();
    let mut dirty = BTreeSet::new();
    let mut reconcile = Instant::now();
    loop {
        let c = {
            let lock = cfg.lock().unwrap();
            if lock["scanRepositories"] == true {
                lock.clone()
            } else {
                Value::Null
            }
        };
        let settings = json!([
            c["scanRepositories"],
            c["repositories"],
            c["repositoryRoots"],
            c["RepositoryRoots"],
            c["workingTreeChecks"],
            c["chart"],
            c["github"]["repositories"],
            c["sessions"],
            c["seats"]
        ]);
        if settings != known || Instant::now() >= reconcile {
            known = settings;
            reconcile = Instant::now() + Duration::from_secs(900);
            watches.clear();
            dirty = if c["scanRepositories"] == true {
                roots(&c)
            } else {
                BTreeSet::new()
            };
            cache.retain(|k, _| dirty.contains(k));
            output.replace(cache.values().cloned().collect());
            for root in &dirty {
                let path = root.clone();
                let tx = tx.clone();
                if let Ok(mut w) =
                    notify::recommended_watcher(move |ev: notify::Result<notify::Event>| {
                        if ev.as_ref().is_ok_and(|e| {
                            e.kind.is_access()
                                || !e.paths.iter().any(|p| {
                                    p.file_name().is_some_and(|n| {
                                        n == "HEAD" || n == "packed-refs" || n == "worktrees"
                                    }) || p.components().any(|c| c.as_os_str() == "refs")
                                })
                        }) {
                            return;
                        }
                        let _ = tx.try_send(path.clone());
                    })
                {
                    let dot = root.join(".git");
                    let common = if dot.is_dir() {
                        dot
                    } else if let Some(d) = git(
                        root,
                        &["rev-parse", "--path-format=absolute", "--git-common-dir"],
                    ) {
                        d.trim().into()
                    } else {
                        continue;
                    };
                    for (dir, mode) in [
                        (common.clone(), NonRecursive),
                        (common.join("refs"), Recursive),
                        (common.join("worktrees"), Recursive),
                    ] {
                        if dir.exists() && w.watch(&dir, mode).is_err() {
                            reconcile = reconcile.min(Instant::now() + Duration::from_secs(60));
                        }
                    }
                    watches.push(w);
                } else {
                    reconcile = reconcile.min(Instant::now() + Duration::from_secs(60));
                }
            }
        }
        if let Some(p) = dirty.pop_first() {
            let started = Instant::now();
            let row = read_one(&p, &c);
            cache.insert(p, row);
            output.replace(cache.values().cloned().collect());
            thread::sleep((started.elapsed() * 4).min(Duration::from_secs(30)));
        } else if let Ok(path) = rx.recv_timeout(Duration::from_millis(500)) {
            thread::sleep(Duration::from_millis(200));
            for p in std::iter::once(path).chain(rx.try_iter()) {
                if cache.contains_key(&p) {
                    dirty.insert(p);
                }
            }
        }
    }
}
fn short(p: &str) -> String {
    if let Some(home) = env::var_os("HOME") {
        if let Ok(tail) = Path::new(p).strip_prefix(home) {
            return format!("~/{}", tail.display());
        }
    }
    p.to_string()
}
fn identity(p: &str) -> String {
    use sha2::{Digest, Sha256};
    format!("local-{:x}", Sha256::digest(p))[..22].into()
}
pub fn privacy(board: &mut Value, share: bool) {
    for s in board["sessions"].as_array_mut().into_iter().flatten() {
        for k in ["Worktree", "Repository", "Checkout"] {
            if let Some(p) = s[k].as_str() {
                s[k] = if p.is_empty() || k == "Checkout" && !share {
                    json!("")
                } else if share {
                    json!(short(p))
                } else {
                    json!(identity(p))
                }
            }
        }
    }
    for r in board["repositories"].as_array_mut().into_iter().flatten() {
        if let Some(p) = r["path"].as_str() {
            r["name"] = json!(Path::new(p)
                .file_name()
                .unwrap_or_default()
                .to_string_lossy());
        }
        for t in r["trees"].as_array_mut().into_iter().flatten() {
            if let Some(p) = t["path"].as_str() {
                t["path"] = json!(if share { short(p) } else { identity(p) });
                t["hidden"] = json!(!share);
            }
        }
        if let Some(p) = r["path"].as_str() {
            r["path"] = json!(if share { short(p) } else { identity(p) });
        }
    }
}
pub fn project(v: &Value) -> Value {
    let mut repos = vec![];
    let mut mapped = BTreeSet::new();
    for r in v["repositories"].as_array().into_iter().flatten() {
        let path = r["path"].as_str().unwrap_or("");
        let mut trees = vec![];
        for t in r["trees"].as_array().into_iter().flatten() {
            let sessions: Vec<_> = v["sessions"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|s| s["Worktree"] == t["path"])
                .map(|s| s["ID"].clone())
                .collect();
            mapped.extend(
                sessions
                    .iter()
                    .filter_map(Value::as_str)
                    .map(str::to_string),
            );
            let branch = r["branches"]
                .as_array()
                .into_iter()
                .flatten()
                .find(|b| b["head"] == t["head"]);
            trees.push(json!({"ID":tree_id(r,t),"Host":r["host"].as_str().unwrap_or("local"),"Path":if t["hidden"]==true{Value::Null}else{t["path"].clone()},"Branch":t["branch"],"RemoteBranch":"","Commit":{"SHA":t["head"],"At":branch.and_then(|b|b["time"].as_i64()).unwrap_or(0)},"Sessions":sessions,"Changes":null,"Dirty":t["changed"],"CheckedAt":t["checked"]}));
        }
        let branches: Vec<_> = r["branches"]
            .as_array()
            .into_iter()
            .flatten()
            .map(|b| json!({"Name":b["name"],"Merged":b["merged"],"Unpushed":b["unpushed"]}))
            .collect();
        let head = trees
            .first()
            .map(|t| t["Commit"].clone())
            .unwrap_or(json!({"SHA":"","At":0}));
        let facts = r["branches"].as_array().map_or(&[][..], Vec::as_slice);
        let c = summary::counts(facts, r["base"].as_str().unwrap_or(""));
        let last = facts
            .iter()
            .filter_map(|b| b["time"].as_i64())
            .max()
            .unwrap_or(0);
        let idle = trees
            .iter()
            .filter(|t| {
                t["Sessions"].as_array().is_some_and(Vec::is_empty)
                    && t["Commit"]["At"]
                        .as_i64()
                        .is_some_and(|at| at > 0 && now() - at > 604800)
            })
            .count();
        let summary = json!({"Branches":c["branches"],"Merged":c["merged"],"Pushed":c["pushed"],"Unpushed":c["unpushed"],"Uncounted":c["uncounted"],"Worktrees":trees.len(),"Idle":idle,"LastCommit":last,"Partial":r["partial"]==true,"Shallow":r["shallow"]==true,"Copies":1});
        let mut owners = r["owners"].as_array().cloned().unwrap_or_default();
        for seat in v["sessions"].as_array().into_iter().flatten() {
            if let Some(project) = seat["Project"].as_str() {
                if summary::project(
                    project,
                    v["repositories"]
                        .as_array()
                        .into_iter()
                        .flatten()
                        .filter_map(|x| x["slug"].as_str()),
                )
                .is_some_and(|s| r["slug"] == s)
                {
                    owners.push(seat["ID"].clone());
                }
            }
        }
        mapped.extend(owners.iter().filter_map(Value::as_str).map(str::to_owned));
        repos.push(json!({"Summary":summary,"Owners":owners,"Host":r["host"].as_str().unwrap_or("local"),"Name":r["name"].as_str().unwrap_or(path),"ID":identity(path),"Trees":trees,"LocalHead":head,"Remote":null,"Slug":r["slug"].as_str().unwrap_or(""),"PeerWorktrees":null,"GitHubStatus":"No GitHub data","ObservedTips":branches.len(),"Branches":branches,"Base":r["base"],"ScannedAt":r["at"],"Failed":r["error"]}));
    }
    let unmapped: Vec<_> = v["sessions"]
        .as_array()
        .into_iter()
        .flatten()
        .filter_map(|s| s["ID"].as_str())
        .filter(|id| !mapped.contains(*id))
        .collect();
    json!({"Repos":repos,"At":v["at"],"Unmapped":unmapped,"Off":if v["scanning"]==false{vec!["local"]}else{vec![]},"History":[]})
}

fn tree_id(r: &Value, t: &Value) -> String {
    let path = t["path"].as_str().unwrap_or("");
    if let Some(device) = r["device"].as_str() {
        identity(&json!([device, path]).to_string())
    } else {
        identity(path)
    }
}
#[test]
fn tree_ids() {
    let cases: Vec<Value> = serde_json::from_str(include_str!(
        "../../../../contracts/v1/server/worktrees.json"
    ))
    .unwrap();
    for case in cases {
        let mut ids = BTreeSet::new();
        for r in case["reports"].as_array().unwrap() {
            let k = tree_id(r, r);
            assert_eq!(k, tree_id(r, r));
            assert!(ids.insert(k));
        }
    }
}
#[test]
fn path_consent() {
    for c in serde_json::from_str::<Vec<Value>>(include_str!(
        "../../../../contracts/v1/collector/paths.json"
    ))
    .unwrap()
    {
        let mut cfg = json!({});
        for step in c["steps"].as_array().unwrap() {
            let op = step["do"].as_str().unwrap();
            // A modern Go opt-in explicitly granted both permissions. Rust requires a separate grant.
            setting(&mut cfg, op.starts_with("on"), op == "on");
            assert_eq!(cfg["scanRepositories"], step["scan"]);
            assert_eq!(cfg["sharePaths"], step["paths"]);
            let mut v = json!({"repositories":[{"path":"/private/repo","trees":[{"path":"/private/tree"}]}]});
            privacy(&mut v, cfg["sharePaths"] == true);
            assert_eq!(
                v["repositories"][0]["trees"][0]["hidden"],
                step["paths"] != true
            );
        }
    }
}
