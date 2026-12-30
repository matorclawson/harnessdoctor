//! `contracts/v1/collector/census-cli.json`: the census command against a fake
//! tmux and ps.

#[path = "../../census/tests/json/mod.rs"]
mod json;

use std::fs;
use std::os::unix::fs::{DirBuilderExt, MetadataExt, PermissionsExt};
use std::os::unix::net::UnixListener;
use std::path::Path;
use std::process::Command;

use json::Json;

fn write(path: &Path, content: &str, mode: u32) {
    fs::write(path, content).unwrap();
    fs::set_permissions(path, fs::Permissions::from_mode(mode)).unwrap();
}

/// `at` is the time of the run.
fn without_time(printed: &str) -> String {
    printed
        .split_inclusive('\n')
        .map(|line| match line.strip_prefix(" \"at\": ") {
            Some(_) => " \"at\": 0,\n",
            None => line,
        })
        .collect()
}

/// Runs the command against a case's fakes: its status, what it printed with the
/// time of the run taken out, and what it said.
fn run(number: usize, c: &Json) -> (Option<i32>, String, String) {
    // A socket's path must be short.
    struct Scratch(std::path::PathBuf);
    impl Drop for Scratch {
        fn drop(&mut self) {
            let _ = fs::remove_dir_all(&self.0);
        }
    }
    let dir = loop {
        let suffix = getrandom::u32().unwrap() & 0xffffff;
        let path = std::env::temp_dir().join(format!("{suffix:06x}"));
        match fs::DirBuilder::new().mode(0o700).create(&path) {
            Ok(()) => break path,
            Err(e) if e.kind() == std::io::ErrorKind::AlreadyExists => continue,
            Err(e) => panic!("fixture {number}: {e}"),
        }
    };
    let cleanup = Scratch(dir.clone());
    let account = fs::metadata(&dir).unwrap().uid();
    let (bin, fake) = (dir.join("bin"), dir.join("fake"));
    let sockets = dir.join(format!("tmux-{account}"));
    for d in [&bin, &fake, &sockets] {
        fs::create_dir(d).unwrap();
    }
    let at = dir.to_str().unwrap();
    let here = |text: &str| text.replace("{dir}", at);
    let f = fake.to_str().unwrap();
    if !c["noTmux"].flag() {
        write(
            &bin.join("tmux"),
            &format!("#!/bin/sh\nn=${{2##*/}}\n[ -f {f}/$n.hangs ] && exec /bin/sleep 5\n/bin/cat {f}/$n.out\n/bin/cat {f}/$n.err >&2\nexit $(/bin/cat {f}/$n.exit)\n"),
            0o700,
        );
    }
    for (socket, v) in c
        .object()
        .get("tmux")
        .map(Json::object)
        .into_iter()
        .flatten()
    {
        write(
            &fake.join(format!("{socket}.out")),
            v["listing"].text(),
            0o600,
        );
        write(
            &fake.join(format!("{socket}.err")),
            v["stderr"].text(),
            0o600,
        );
        write(
            &fake.join(format!("{socket}.exit")),
            &v["exit"].number().to_string(),
            0o600,
        );
        if v["hangs"].flag() {
            write(&fake.join(format!("{socket}.hangs")), "", 0o600);
        }
    }
    let uid = account.to_string();
    write(
        &fake.join("comm"),
        &c["names"].text().replace("{uid}", &uid),
        0o600,
    );
    write(
        &fake.join("args"),
        &c["process"].text().replace("{uid}", &uid),
        0o600,
    );
    let exit = u8::from(c["psFails"].flag());
    let files = |key: &str| c.object().get(key).map(Json::object).into_iter().flatten();
    for (path, content) in files("home") {
        let path = dir.join(path);
        fs::create_dir_all(path.parent().unwrap()).unwrap();
        write(&path, &here(content.text()), 0o600);
    }
    for (pids, content) in files("starts") {
        write(&fake.join(format!("starts.{pids}")), content.text(), 0o600);
    }
    for (pids, content) in files("lsof") {
        write(
            &fake.join(format!("lsof.{pids}")),
            &here(content.text()),
            0o600,
        );
    }
    let status = |key: &str| c.object().get(key).map_or(0, Json::number);
    // ps -o pid=,lstart= -p LIST, in UTC and the C locale, or
    // ps -axww -o pid=,ppid=,uid=,FORMAT=
    write(
        &bin.join("ps"),
        &format!("#!/bin/sh\nif [ \"$1\" = -o ]; then\n[ \"$LC_ALL,$TZ\" = C,UTC0 ] && /bin/cat {f}/starts.$4\nexit {}\nfi\nf=${{3##*,}}\n/bin/cat {f}/${{f%=}}\nexit {exit}\n", status("startsExit")),
        0o700,
    );
    // lsof -n -P -a -p LIST -Fpn
    write(
        &bin.join("lsof"),
        &format!(
            "#!/bin/sh\n/bin/cat {f}/lsof.$5\nexit {}\n",
            status("lsofExit")
        ),
        0o700,
    );
    let open: Vec<UnixListener> = c["sockets"]
        .list()
        .iter()
        .map(|s| UnixListener::bind(sockets.join(s.text())).unwrap())
        .collect();
    for file in c["files"].list() {
        write(&sockets.join(file.text()), "", 0o600);
    }
    let mut command = Command::new(env!("CARGO_BIN_EXE_harnessdoctor"));
    command
        .arg("census")
        .args(c["args"].list().iter().map(|a: &Json| here(a.text())))
        .env("PATH", &bin)
        .env("TMUX_TMPDIR", &dir)
        .env("HOME", &dir);
    if c.object().get("noHome").is_some_and(Json::flag) {
        command.env_remove("HOME");
    }
    let ran = command.output().unwrap();
    drop(open);
    drop(cleanup);
    let printed = String::from_utf8(ran.stdout).unwrap().replace(at, "{dir}");
    let said = String::from_utf8(ran.stderr).unwrap().replace(at, "{dir}");
    (ran.status.code(), without_time(&printed), said)
}

/// Where the port is stricter than Go, which the shared cases cannot hold: with
/// no `HOME` not even a log held open is read.
#[test]
fn with_no_home_no_record_is_read() {
    let case = json::parse(
        r#"{"name": "no-home", "noHome": true, "args": ["--emails", "--socket", "{dir}/main"],
        "tmux": {"main": {"listing": "%1\t0\t10\talpha\n"}},
        "names": "10 1 {uid} bash\n60 10 {uid} agy\n",
        "process": "10 1 {uid} -bash\n60 10 {uid} agy --model gemini-3-pro\n",
        "home": {".gemini/antigravity-cli/log/cli-20261226_1.log": "I1226 12:00:00.000000 973 server_oauth.go:251] applyAuthResult: email=g@example.test, authMethod=consumer\n"},
        "starts": {"60": "60 Thu Jan  1 00:33:20 1970\n"},
        "lsof": {"60": "p60\nn{dir}/.gemini/antigravity-cli/log/cli-20261226_1.log\n"}}"#,
    );
    let (_, printed, _) = run(100, &case);
    assert!(printed.contains(r#""model": "gemini-3-pro""#), "{printed}");
    assert!(printed.contains(r#""started": 2000"#), "{printed}");
    assert!(
        printed.contains(r#""config_email": "unknown""#),
        "{printed}"
    );
    assert!(!printed.contains("example.test"), "{printed}");
}

#[test]
fn census_command() {
    check_cases(false)
}
#[test]
fn census_live_socket_entries() {
    check_cases(true)
}
fn check_cases(sockets: bool) {
    let source = fs::read_to_string(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../../../contracts/v1/collector/census-cli.json"
    ))
    .unwrap();
    let cases = json::parse(&source);
    for (number, c) in cases.list().iter().enumerate() {
        let name = c["name"].text();
        // Linux reads /proc in place of lsof.
        if c["darwin"].flag() && !cfg!(target_os = "macos") {
            continue;
        }
        if c["sockets"].list().is_empty() == sockets {
            continue;
        }
        let want = &c["want"];
        let (code, printed, said) = run(number, c);
        assert_eq!(
            code,
            Some(want["exit"].number() as i32),
            "{name}: it said {said:?} and printed {printed}"
        );
        assert_eq!(printed, want["stdout"].text(), "{name}");
        match want["stderrPrefix"].text() {
            "" => assert_eq!(said, want["stderr"].text(), "{name}"),
            prefix => assert!(said.starts_with(prefix), "{name}: {said:?}"),
        }
    }
}
