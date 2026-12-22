use std::process::Command;

fn run(args: &[&str]) -> (i32, String, String) {
    let o = Command::new(env!("CARGO_BIN_EXE_harnessdoctor-census"))
        .arg("gateways")
        .args(args)
        .output()
        .unwrap();
    (
        o.status.code().unwrap_or(-1),
        String::from_utf8_lossy(&o.stdout).into_owned(),
        String::from_utf8_lossy(&o.stderr).into_owned(),
    )
}

#[test]
fn a_hermes_home_with_no_process_is_a_row_of_a_gateway_that_is_not_running() {
    let home = std::env::temp_dir().join(format!("hd-fleet-{}", std::process::id()));
    let _ = std::fs::remove_dir_all(&home);
    std::fs::create_dir_all(&home).unwrap();
    // A pid that is no process, and a command line with a token that must not appear.
    std::fs::write(
        home.join("gateway.pid"),
        r#"{"pid":999999,"kind":"hermes-gateway","argv":["hermes","gateway","--token","SECRET-TOKEN"],"hermes_home":"/x"}"#,
    )
    .unwrap();
    std::fs::write(
        home.join("gateway_state.json"),
        r#"{"gateway_state":"running","active_agents":0,"platforms":{"slack":{"state":"connected"}},"updated_at":"2020-01-01T00:00:00Z"}"#,
    )
    .unwrap();
    let (code, out, err) = run(&["--hermes-home", home.to_str().unwrap()]);
    assert_eq!(code, 0, "{err}");
    assert!(out.contains("\"schema\": \"hd.fleet.v1\""), "{out}");
    assert!(out.contains("\"kind\": \"hermes\""), "{out}");
    // The stamp is years old: stale, whatever the file says.
    assert!(out.contains("\"state\": \"stale\""), "{out}");
    assert!(out.contains("\"name\": \"slack\""), "{out}");
    assert!(!out.contains("SECRET") && !out.contains("--token"), "{out}");
    let _ = std::fs::remove_dir_all(&home);
}

#[test]
fn an_unknown_option_is_a_usage_error() {
    let (code, out, err) = run(&["--nope"]);
    assert_eq!((code, out.as_str()), (2, ""));
    assert!(err.contains("usage"), "{err}");
}
