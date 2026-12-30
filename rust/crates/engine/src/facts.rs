//! Attribute board states to the evidence that actually drove the rule.
use super::*;
pub fn machine(measured: &str, last: &str, recorded: &str) -> String {
    if !measured.is_empty()
        && measured.len() <= 128
        && measured
            .bytes()
            .all(|c| c.is_ascii_alphanumeric() || b"._-".contains(&c))
    {
        measured
    } else if !last.is_empty() {
        last
    } else {
        recorded
    }
    .to_owned()
}
pub fn attribution(rule: &str) -> (&'static str, &'static str) {
    match rule {
        "" => ("", ""),
        "context.threshold" | "context.tokens" => ("transcript", "usage"),
        "idle.open-work" => ("message service", "at"),
        "activity.changed" | "progress.unchanged" => ("screen and transcript", "at"),
        "capture.unavailable" | "harness.exited" => ("tmux", "at"),
        r if r.starts_with("mail.") => ("message service", "at"),
        r if r.starts_with("pane.") || r.starts_with("tmux.") => ("tmux", "at"),
        r if r.starts_with("process") || r.starts_with("runner.") => ("process table", "at"),
        r if r.starts_with("offline.") => ("host's record of closed sessions", "since"),
        r if r.starts_with("collector.") => ("server's record of the collector", "since"),
        _ => ("screen", "at"),
    }
}
pub fn annotate(row: &mut Value) {
    let (source, clock) = attribution(row["Rule"].as_str().unwrap_or(""));
    row["FlagSource"] = json!(source);
    row["FlagAt"] = match clock {
        "at" => row["At"].clone(),
        "usage" => row["Usage"]["At"].clone(),
        "since" => row["Since"].clone(),
        _ => json!(0),
    };
}
pub(super) fn subset(v: &Value, fields: &[&str]) -> Value {
    let mut data = json!({});
    for f in fields {
        if let Some(x) = v.get(*f) {
            if x.is_string() || x.is_number() || x.is_boolean() {
                data[*f] = x.clone()
            }
        }
    }
    data
}
pub fn reader(row: &Value) -> Value {
    let mut public = subset(
        row,
        &[
            "ID",
            "Name",
            "Host",
            "CLI",
            "State",
            "Rule",
            "Since",
            "Activity",
            "At",
            "Window",
            "Started",
            "Config",
            "FlagAt",
            "FlagSource",
        ],
    );
    public["Usage"] = subset(
        &row["Usage"],
        &[
            "At",
            "Effort",
            "Model",
            "ModelAt",
            "ModelOpen",
            "ModelSince",
            "Tokens",
            "Version",
        ],
    );
    if row["Mail"].is_object() {
        public["Mail"] = subset(&row["Mail"], &["Oldest", "Unread", "Pending"])
    }
    public
}
#[cfg(test)]
mod tests {
    use super::*;
    macro_rules! fixture {
        ($file:literal) => {
            serde_json::from_str::<Value>(include_str!(concat!("../../../../contracts/v1/", $file)))
                .unwrap()
        };
    }
    #[test]
    fn sources() {
        for c in fixture!("server/sources.json").as_array().unwrap() {
            let (s, t) = attribution(c["rule"].as_str().unwrap());
            assert_eq!(s, c["source"]);
            assert_eq!(t, c["time"]);
        }
    }
    #[test]
    fn hosts() {
        for c in fixture!("collector/hosts.json").as_array().unwrap() {
            assert_eq!(
                machine(
                    c["measured"].as_str().unwrap(),
                    "",
                    c["recorded"].as_str().unwrap()
                ),
                c["want"]
            )
        }
        assert_eq!(machine("bad\nname", "prior", "other"), "prior");
    }
    #[test]
    fn runners() {
        for c in fixture!("collector/runners.json").as_array().unwrap() {
            let (s, r) = harnessdoctor_census::liveness::absent(
                c["place"].as_str().unwrap(),
                c["listening"] == true,
            );
            assert_eq!(s, c["state"]);
            assert_eq!(r, c["rule"]);
        }
    }
    #[test]
    fn rewrite_refused() {
        for c in fixture!("collector/rewrite-refused.json")
            .as_array()
            .unwrap()
        {
            assert!(
                parse_config(c["inventory"].as_str().unwrap().as_bytes()).is_err(),
                "{}",
                c["name"]
            )
        }
    }
    #[test]
    fn reader_fields() {
        let c = fixture!("server/reader.json");
        let fields = |k: &str| {
            let mut v = json!({});
            for f in c[k].as_array().unwrap() {
                v[f.as_str().unwrap()] = json!(1)
            }
            v
        };
        let mut v = fields("row");
        v["Mail"] = fields("mail");
        v["Usage"] = fields("usage");
        let expected = v.clone();
        v["Checkout"] = json!("/secret");
        v["Mail"]["content"] = json!("hidden");
        v["Usage"]["prompt"] = json!("hidden");
        assert_eq!(reader(&v), expected);
    }
}
