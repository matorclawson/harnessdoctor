//! Application-side layout and migration. Only Nonlinear may activate releases or service units.
use super::*;
use sha2::{Digest, Sha256};
use std::os::unix::fs::DirBuilderExt;
pub const PRODUCT: &str = "ac.zeo.harnessdoctor";
pub struct Layout {
    pub role: String,
    pub config: PathBuf,
    pub state: PathBuf,
    pub logs: PathBuf,
    pub root: PathBuf,
    pub bin: PathBuf,
    pub unit: PathBuf,
    pub old: PathBuf,
    pub system: bool,
}
pub fn system() -> bool {
    env::current_exe().is_ok_and(|p| {
        p.starts_with("/opt/ac.zeo/apps")
            || p.starts_with("/usr/local/libexec/ac.zeo.harnessdoctor")
    }) || env::var_os("HD_SCOPE").as_deref() == Some(std::ffi::OsStr::new("system"))
}
impl Layout {
    pub fn new(role: &str, sys: bool) -> ResultHD<Self> {
        if !matches!(role, "server" | "collector") {
            return Err("invalid service".into());
        }
        let home = if sys {
            PathBuf::from("/")
        } else {
            PathBuf::from(env::var_os("HOME").ok_or("missing HOME")?)
        };
        if !home.is_absolute() {
            return Err("invalid HOME".into());
        }
        Ok(Self::for_host(&home, role, sys, cfg!(target_os = "macos")))
    }
    fn for_host(h: &Path, r: &str, system: bool, mac: bool) -> Self {
        let role = format!("{PRODUCT}.{r}");
        let data = h.join(if mac {
            "Library/Application Support"
        } else {
            ".local/share"
        });
        let old = data.join(format!("{PRODUCT}.cli")).join(&role);
        let root = if system {
            PathBuf::from("/opt/ac.zeo/apps").join(PRODUCT)
        } else {
            data.join(PRODUCT)
        };
        let bin = if system {
            PathBuf::from("/opt/ac.zeo/bin")
        } else {
            data.join("ac.zeo/bin")
        }
        .join("harnessdoctor");
        let (cfg, st, lg, units) = match (system, mac) {
            (true, false) => (
                PathBuf::from("/etc/ac.zeo/apps").join(PRODUCT),
                PathBuf::from("/var/lib/ac.zeo").join(PRODUCT),
                PathBuf::from("/var/log/ac.zeo/harnessdoctor"),
                PathBuf::from("/etc/systemd/system"),
            ),
            (true, true) => (
                "/Library/Application Support/ac.zeo/harnessdoctor".into(),
                "/private/var/db/ac.zeo/harnessdoctor".into(),
                "/Library/Logs/ac.zeo/harnessdoctor".into(),
                "/Library/LaunchDaemons".into(),
            ),
            (false, true) => (
                h.join(".config/ac.zeo/harnessdoctor"),
                root.clone(),
                h.join("Library/Logs/ac.zeo/harnessdoctor"),
                h.join("Library/LaunchAgents"),
            ),
            (false, false) => (
                h.join(".config/ac.zeo/harnessdoctor"),
                root.clone(),
                h.join(".local/state/ac.zeo/harnessdoctor/logs"),
                h.join(".config/systemd/user"),
            ),
        };
        let unit = units.join(format!("{role}.{}", if mac { "plist" } else { "service" }));
        Self {
            config: cfg.join(&role).join("sessions.json"),
            state: st.join(&role),
            logs: lg.join(&role),
            unit,
            role,
            old,
            root,
            bin,
            system,
        }
    }
    pub fn info(&self) -> Value {
        json!({"service":self.role,"binary":self.bin,"unit":self.unit,"config":self.config,"state":self.state,"history":self.state.join("observations"),"logs":self.logs,"backups":self.state.join("backups"),"releases":self.root.join("releases"),"current":self.root.join("current"),"scope":if self.system{"system"}else{"user"},"activation":"blocked","authority":"nonlinear","trust":"/etc/ac.zeo/trust/release-trust.pub"})
    }
    pub fn read_config(&self) -> ResultHD<PathBuf> {
        if intent_file(self).try_exists()? {
            return Err("incomplete migration, run harnessdoctor migrate-paths".into());
        }
        if !self.config.try_exists()?
            && !self.system
            && self.old.join("sessions.json").try_exists()?
        {
            eprintln!(
                "Deprecated inventory read only. Run harnessdoctor migrate-paths --service {}",
                self.role.rsplit('.').next().unwrap()
            );
            return Ok(self.old.join("sessions.json"));
        }
        Ok(self.config.clone())
    }
}
fn mkdir(p: &Path) -> io::Result<()> {
    fs::DirBuilder::new().mode(0o700).recursive(true).create(p)
}
fn copy_tree(src: &Path, dst: &Path) -> ResultHD<()> {
    let meta = fs::symlink_metadata(src)?;
    if meta.is_dir() {
        mkdir(dst)?;
        for child in fs::read_dir(src)? {
            let child = child?;
            copy_tree(&child.path(), &dst.join(child.file_name()))?;
        }
        fs::File::open(dst)?.sync_all()?;
    } else if meta.is_file() {
        let mut input = fs::File::open(src)?;
        let mut output = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .mode(0o600)
            .open(dst)?;
        io::copy(&mut input, &mut output)?;
        output.sync_all()?;
        if hash(src)? != hash(dst)? {
            return Err("migration digest mismatch".into());
        }
    } else {
        return Err("unsupported link, socket or special file in legacy home".into());
    }
    Ok(())
}
fn hash(p: &Path) -> ResultHD<Vec<u8>> {
    let mut h = Sha256::new();
    io::copy(&mut fs::File::open(p)?, &mut h)?;
    Ok(h.finalize().to_vec())
}
fn check_tree(root: &Path) -> ResultHD<()> {
    for entry in fs::read_dir(root)? {
        let file = entry?;
        if file.file_type()?.is_dir() {
            check_tree(&file.path())?
        } else if file.file_name() == "journal.v1" {
            hd_journal::inspect(root)?;
        }
    }
    Ok(())
}
fn tree_hash(p: &Path) -> ResultHD<String> {
    let m = fs::symlink_metadata(p)?;
    if m.is_file() {
        return Ok(format!("file:{:x}", Sha256::digest(hash(p)?)));
    }
    if !m.is_dir() {
        return Err("invalid staged entry".into());
    }
    let mut paths = fs::read_dir(p)?
        .map(|e| e.map(|f| f.path()))
        .collect::<io::Result<Vec<_>>>()?;
    paths.sort();
    let mut h = Sha256::new();
    for f in paths {
        let name = f.file_name().unwrap().as_encoded_bytes();
        h.update((name.len() as u64).to_be_bytes());
        h.update(name);
        h.update(tree_hash(&f)?);
    }
    Ok(format!("dir:{:x}", h.finalize()))
}
fn intent_file(l: &Layout) -> PathBuf {
    l.state.with_added_extension("migration-intent.json")
}
fn resume(l: &Layout) -> ResultHD<Value> {
    let file = intent_file(l);
    let plan: Value = serde_json::from_slice(&fs::read(&file)?)?;
    if plan["role"] != l.role || plan["phase"] != "committing" {
        return Err("invalid migration intent".into());
    }
    let stage_id = plan["stage"].as_u64().ok_or("missing stage")?;
    let mut moves = vec![];
    if !plan["logs"].is_null() {
        moves.push((&l.logs, &plan["logs"]))
    }
    moves.push((&l.state, &plan["state"]));
    for (dest, digest) in &moves {
        let stage = dest.with_added_extension(format!("stage-{stage_id}"));
        if stage.try_exists()? == dest.try_exists()? {
            return Err("ambiguous migration destination".into());
        }
        let path = if stage.try_exists()? { &stage } else { dest };
        if tree_hash(path)? != **digest {
            return Err("migration tree digest mismatch".into());
        }
    }
    if l.config.try_exists()? && tree_hash(&l.config)? != plan["inventory"] {
        return Err("inventory conflict".into());
    }
    for (dest, _) in moves {
        let stage = dest.with_added_extension(format!("stage-{stage_id}"));
        if stage.try_exists()? {
            fs::rename(stage, dest)?;
        }
        fs::File::open(dest.parent().unwrap())?.sync_all()?;
    }
    let source = l.state.join("migration.inventory.json");
    config(&source)?;
    if tree_hash(&source)? != plan["inventory"] {
        return Err("inventory digest mismatch".into());
    }
    if !l.config.try_exists()? {
        atomic(&l.config, &fs::read(source)?)?;
    }
    fs::remove_file(&file)?;
    fs::File::open(file.parent().unwrap())?.sync_all()?;
    Ok(json!({"state":"resumed","service":l.role}))
}
fn migrate(l: &Layout, apply: bool) -> ResultHD<Value> {
    let src = l.old.join("sessions.json");
    let receipt = l.state.join("migration.json");
    if l.system {
        return Err("system migration requires a Nonlinear host profile".into());
    }
    if intent_file(l).try_exists()? {
        if !apply {
            return Ok(json!({"state":"resume_required","service":l.role}));
        }
        let _guard = lock(&l.state)?;
        return resume(l);
    }
    if receipt.try_exists()? && l.config.try_exists()? {
        config(&l.config)?;
        return Ok(json!({"state":"already_migrated","service":l.role}));
    }
    if !src.is_file() {
        return Ok(json!({"state":"no_legacy_inventory","service":l.role}));
    }
    if l.config.try_exists()? {
        return Err("canonical inventory exists, refusing overwrite".into());
    }
    if !apply {
        return Ok(
            json!({"state":"planned","source":l.old,"destination":l.info(),"units":"Nonlinear must reconcile the existing label and restart after a signed release"}),
        );
    }
    if !fs::symlink_metadata(&l.old)?.is_dir() {
        return Err("invalid legacy home".into());
    }
    let mut cfg = config(&src)?;
    let parent = l.state.parent().unwrap();
    mkdir(parent)?;
    let _guard = lock(&l.state)?;
    if receipt.try_exists()? && !l.config.try_exists()? {
        let staged = l.state.join("migration.inventory.json");
        config(&staged)?;
        atomic(&l.config, &fs::read(staged)?)?;
        return Ok(json!({"state":"resumed","service":l.role}));
    }
    if l.state.try_exists()? || l.logs.try_exists()? {
        return Err("destination exists, refusing to merge unrelated data".into());
    }
    let stage = parent.join(format!("{}.stage-{}", l.role, std::process::id()));
    fs::DirBuilder::new().mode(0o700).create(&stage)?;
    let logstage = l
        .logs
        .with_added_extension(format!("stage-{}", std::process::id()));
    let mut staged_logs = false;
    let result = (|| -> ResultHD<Value> {
        check_tree(&l.old)?;
        copy_tree(&l.old, &stage.join("backups/alpha3"))?;
        for f in fs::read_dir(&l.old)? {
            let f = f?;
            let name = f.file_name();
            if name == "sessions.json" {
                continue;
            }
            if name == "backups" || name == "migration.json" || name == "migration.inventory.json" {
                return Err("reserved source name".into());
            }
            if name == "service.log" {
                mkdir(logstage.parent().unwrap())?;
                fs::DirBuilder::new().mode(0o700).create(&logstage)?;
                staged_logs = true;
                copy_tree(&f.path(), &logstage.join("service.log"))?
            } else {
                copy_tree(&f.path(), &stage.join(name))?
            }
        }
        fn rebase(v: &mut Value, src: &Path, dst: &Path) {
            match v {
                Value::String(s) => {
                    if let Ok(rel) = Path::new(s).strip_prefix(src) {
                        *s = dst.join(rel).to_string_lossy().into_owned()
                    }
                }
                Value::Array(a) => {
                    for x in a {
                        rebase(x, src, dst)
                    }
                }
                Value::Object(o) => {
                    for x in o.values_mut() {
                        rebase(x, src, dst)
                    }
                }
                _ => {}
            }
        }
        rebase(&mut cfg, &l.old, &l.state);
        let data = serde_json::to_vec_pretty(&cfg)?;
        atomic(&stage.join("migration.inventory.json"), &data)?;
        config(&stage.join("migration.inventory.json"))?;
        check_tree(&stage)?;
        let result = json!({"state":"copied","backup":l.state.join("backups/alpha3"),"verified":["config","file digests","journal frames"],"serviceActivation":"blocked","liveHealth":"pending Nonlinear"});
        atomic(&stage.join("migration.json"), &serde_json::to_vec(&result)?)?;
        let logs = if staged_logs {
            fs::File::open(&logstage)?.sync_all()?;
            fs::File::open(logstage.parent().unwrap())?.sync_all()?;
            Some(tree_hash(&logstage)?)
        } else {
            None
        };
        let plan = json!({"phase":"committing","role":l.role,"stage":std::process::id(),"state":tree_hash(&stage)?,"logs":logs,"inventory":tree_hash(&stage.join("migration.inventory.json"))?});
        atomic(&intent_file(l), &serde_json::to_vec(&plan)?)?;
        resume(l)?;
        Ok(result)
    })();
    if result.is_err() && !intent_file(l).try_exists().unwrap_or(true) {
        let _ = fs::remove_dir_all(stage);
        if staged_logs {
            let _ = fs::remove_dir_all(logstage);
        }
    }
    result
}
pub fn run(cmd: &str, role: &str, sys: bool, dry: bool, bundle: Option<&String>) -> ResultHD<()> {
    let l = Layout::new(role, sys)?;
    let result = match cmd {
        "paths" => l.info(),
        "migrate-paths" => migrate(&l, !dry)?,
        "install" | "upgrade" => {
            let mut v = l.info();
            if let Some(path) = bundle {
                v["verified"] = release::verify(Path::new(path))?
            } else if !dry {
                return Err("missing option --bundle DIR with signed MANIFEST.json".into());
            }
            if !dry {
                return Err(
                    "production activation blocked, deploy through an approved Nonlinear profile"
                        .into(),
                );
            }
            v
        }
        _ => return Err("invalid deployment action".into()),
    };
    println!("{result}");
    Ok(())
}
#[test]
fn layout_matrix() {
    for mac in [true, false] {
        for system in [true, false] {
            for role in ["collector", "server"] {
                let l = Layout::for_host(Path::new("/home/example"), role, system, mac);
                assert!(l
                    .unit
                    .file_name()
                    .unwrap()
                    .to_str()
                    .unwrap()
                    .starts_with(&l.role));
                assert!(l.root.ends_with(PRODUCT));
                assert!(l.bin.ends_with("ac.zeo/bin/harnessdoctor"));
                assert!(l.config.ends_with(format!("{}/sessions.json", l.role)));
            }
        }
    }
}
#[test]
fn resume_all_publication_boundaries() {
    for boundary in 0..=3 {
        let root = env::temp_dir().join(format!(
            "ac.zeo.harnessdoctor.intent-{}-{boundary}",
            std::process::id()
        ));
        let l = Layout::for_host(&root, "server", false, false);
        let state = l.state.with_added_extension("stage-42");
        let logs = l.logs.with_added_extension("stage-42");
        mkdir(&state).unwrap();
        mkdir(&logs).unwrap();
        let inventory = state.join("migration.inventory.json");
        atomic(&inventory,br#"{"sessions":[],"staleSeconds":300,"loopSamples":6,"contextFraction":0.85,"alertSeconds":120}"#).unwrap();
        atomic(&logs.join("service.log"), b"old").unwrap();
        atomic(&state.join("migration.json"), b"{}").unwrap();
        let intent = json!({"phase":"committing","role":l.role,"stage":42,"inventory":tree_hash(&inventory).unwrap(),"logs":tree_hash(&logs).unwrap(),"state":tree_hash(&state).unwrap()});
        atomic(&intent_file(&l), &serde_json::to_vec(&intent).unwrap()).unwrap();
        if boundary >= 1 {
            fs::rename(&logs, &l.logs).unwrap();
        }
        if boundary >= 2 {
            fs::rename(&state, &l.state).unwrap();
        }
        if boundary == 3 {
            atomic(
                &l.config,
                &fs::read(l.state.join("migration.inventory.json")).unwrap(),
            )
            .unwrap();
        }
        assert!(l.read_config().is_err());
        if boundary == 1 {
            atomic(&l.logs.join("service.log"), b"tamper").unwrap();
            assert!(migrate(&l, true).is_err());
            assert!(!l.config.exists());
            atomic(&l.logs.join("service.log"), b"old").unwrap();
        }
        assert_eq!(migrate(&l, true).unwrap()["state"], "resumed");
        assert_eq!(migrate(&l, true).unwrap()["state"], "already_migrated");
        assert_eq!(fs::read(l.logs.join("service.log")).unwrap(), b"old");
        fs::remove_dir_all(root).unwrap();
    }
}
