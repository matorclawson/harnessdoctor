//! Bounded GitHub owner polling. The broker owns installation key custody.
use super::*;
use std::os::unix::fs::{MetadataExt, PermissionsExt};
use time::{format_description::well_known::Rfc3339, OffsetDateTime};
const QUERY: &str = r#"query($owner:String!,$after:String){
 rateLimit{remaining resetAt}
 repositoryOwner(login:$owner){repositories(first:20,after:$after,ownerAffiliations:OWNER,orderBy:{field:PUSHED_AT,direction:DESC}){
 pageInfo{hasNextPage endCursor}
 nodes{nameWithOwner isArchived isFork isPrivate pushedAt
 defaultBranchRef{name target{... on Commit{oid committedDate statusCheckRollup{state}}}}
 refs(refPrefix:"refs/heads/",first:1){totalCount}
 all:pullRequests(first:1){totalCount}
 open:pullRequests(first:10,states:OPEN,orderBy:{field:UPDATED_AT,direction:DESC}){totalCount nodes{number title headRefName isDraft createdAt updatedAt commits(last:1){nodes{commit{statusCheckRollup{state}}}}}}
 aged:pullRequests(first:100,states:OPEN,orderBy:{field:CREATED_AT,direction:ASC}){nodes{number createdAt updatedAt commits(last:1){nodes{commit{committedDate}}}}}
 merged:pullRequests(first:5,states:MERGED,orderBy:{field:UPDATED_AT,direction:DESC}){totalCount nodes{number mergedAt createdAt updatedAt}}
 }}}}"#;
fn stamp(v: &Value) -> Option<i64> {
    Some(
        OffsetDateTime::parse(v.as_str()?, &Rfc3339)
            .ok()?
            .unix_timestamp(),
    )
}
fn iso(at: i64) -> String {
    OffsetDateTime::from_unix_timestamp(at)
        .ok()
        .and_then(|t| t.format(&Rfc3339).ok())
        .unwrap_or_default()
}
fn ages(total: u64, rows: &[Value], at: i64) -> Value {
    let mut old = 0;
    let mut quiet = 0;
    let mut since = i64::MAX;
    let mut unknown = false;
    let mut last = None;
    for p in rows {
        let (Some(start), Some(updated)) = (stamp(&p["created"]), stamp(&p["updated"])) else {
            unknown = true;
            continue;
        };
        last = Some(start);
        let Some(commit) = stamp(&p["committed"]) else {
            unknown = true;
            continue;
        };
        let when = start.max(commit);
        if at - when > 172800 {
            old += 1;
            since = since.min(when)
        }
        if at - updated > 172800 {
            quiet += 1
        }
    }
    json!({"Old":old,"Quiet":quiet,"OldSince":iso(since),"AgeUnknown":unknown,"More":(rows.len() as u64)<total&&last.is_none_or(|t|at-t>172800)})
}
fn nodes(v: &Value) -> &[Value] {
    v["nodes"].as_array().map_or(&[], Vec::as_slice)
}
fn pr(v: &Value, state: &str) -> Value {
    if v["number"].is_null() {
        return Value::Null;
    }
    json!({"Number":v["number"],"State":state,"CreatedAt":v["createdAt"],"UpdatedAt":v["updatedAt"]})
}
fn project(n: &Value, at: i64) -> Option<Value> {
    let name = n["nameWithOwner"].as_str()?;
    let total = n["open"]["totalCount"].as_u64()?;
    let read=nodes(&n["aged"]).iter().map(|p|json!({"created":p["createdAt"],"updated":p["updatedAt"],"committed":p["commits"]["nodes"][0]["commit"]["committedDate"]})).collect::<Vec<_>>();
    let mut row = ages(total, &read, at);
    let mut branch = json!({});
    let mut prs = vec![];
    for p in nodes(&n["open"]) {
        if let Some(head) = p["headRefName"].as_str() {
            if branch.get(head).is_none() {
                branch[head] = pr(p, "OPEN")
            }
        }
        prs.push(json!({"Number":p["number"],"Title":p["title"],"Draft":p["isDraft"],"Checks":p["commits"]["nodes"][0]["commit"]["statusCheckRollup"]["state"].as_str().unwrap_or("")}));
    }
    let merged = nodes(&n["merged"])
        .iter()
        .max_by_key(|v| stamp(&v["mergedAt"]))
        .unwrap_or(&Value::Null);
    let head = &n["defaultBranchRef"]["target"];
    let remote = json!({"At":at,"PushedAt":stamp(&n["pushedAt"]),"LastMerge":stamp(&merged["mergedAt"]),"OldestOpen":pr(&n["aged"]["nodes"][0],"OPEN"),"Branches":n["refs"]["totalCount"],"Total":n["all"]["totalCount"],"Open":total,"Merged":n["merged"]["totalCount"],"Latest":pr(merged,"MERGED"),"DefaultBranch":n["defaultBranchRef"]["name"],"Commit":{"SHA":head["oid"].as_str().unwrap_or(""),"At":stamp(&head["committedDate"]).unwrap_or(0)},"BranchPR":branch,"Sample":0,"MedianHours":0,"P90Hours":0});
    let fields = json!({"Name":name,"Archived":n["isArchived"],"Fork":n["isFork"],"Private":n["isPrivate"],"Checks":head["statusCheckRollup"]["state"].as_str().unwrap_or(""),"Open":total,"PRs":prs,"MergedNumber":merged["number"],"MergedAt":merged["mergedAt"],"Remote":remote});
    row.as_object_mut()?.extend(fields.as_object()?.clone());
    Some(row)
}
fn fetch(
    owner: &str,
    at: i64,
    mut request: impl FnMut(&Value) -> Result<Value, i64>,
) -> Result<Value, i64> {
    let mut repos = vec![];
    let mut after = Value::Null;
    let mut seen = std::collections::HashSet::new();
    let mut partial = false;
    for page in 0..50 {
        let answer = request(&after)?;
        let limit = &answer["data"]["rateLimit"];
        let reset = stamp(&limit["resetAt"]).unwrap_or(at + 300);
        if answer["errors"].as_array().is_some_and(|v| !v.is_empty()) {
            return Err(reset);
        }
        let data = &answer["data"]["repositoryOwner"]["repositories"];
        for n in data["nodes"].as_array().ok_or(at + 300)? {
            repos.push(project(n, at).ok_or(at + 300)?);
        }
        if !data["pageInfo"]["hasNextPage"].as_bool().ok_or(at + 300)? {
            break;
        }
        if limit["remaining"] == 0 {
            return Err(reset);
        }
        if page == 49 {
            partial = true;
            break;
        }
        let cursor = data["pageInfo"]["endCursor"].as_str().ok_or(at + 300)?;
        if !seen.insert(cursor.to_string()) {
            return Err(at + 300);
        }
        after = json!(cursor);
    }
    let mut old = 0;
    let mut quiet = 0;
    let mut earliest = i64::MAX;
    for r in &repos {
        if r["Archived"] == true {
            continue;
        }
        old += r["Old"].as_u64().unwrap_or(0);
        quiet += r["Quiet"].as_u64().unwrap_or(0);
        partial |= r["More"] == true || r["AgeUnknown"] == true;
        earliest = earliest.min(stamp(&r["OldSince"]).unwrap_or(i64::MAX))
    }
    Ok(
        json!({"Name":owner,"At":at,"Status":"Read","Repos":repos,"Old":old,"Quiet":quiet,"Partial":partial,"OldSince":iso(earliest)}),
    )
}
fn token(path: &Path) -> Option<String> {
    let f = fs::OpenOptions::new()
        .read(true)
        .custom_flags(
            rustix::fs::OFlags::NOFOLLOW.bits() as i32 | rustix::fs::OFlags::NONBLOCK.bits() as i32,
        )
        .open(path)
        .ok()?;
    let m = f.metadata().ok()?;
    if !m.is_file()
        || m.uid() != rustix::process::geteuid().as_raw()
        || m.permissions().mode() & 0o077 != 0
        || m.len() > 4096
    {
        return None;
    }
    let mut s = String::new();
    f.take(4097).read_to_string(&mut s).ok()?;
    let s = s.trim();
    (s.starts_with("ghs_") && s.len() <= 4096 && s.bytes().all(|c| c.is_ascii_graphic()))
        .then(|| s.into())
}
pub fn start(cfg: &Value, feed: history::Shared) -> ResultHD<()> {
    let Some(owners) = cfg["github"].get("owners") else {
        return Ok(());
    };
    let owners = owners
        .as_object()
        .filter(|o| o.len() <= 32)
        .ok_or("invalid GitHub owners")?;
    let mut tasks = vec![];
    for (name, path) in owners {
        if name.is_empty()
            || name.len() > 39
            || !name.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-')
        {
            return Err("invalid GitHub owner".into());
        }
        let path = PathBuf::from(path.as_str().ok_or("invalid token file")?);
        if !path.is_absolute() {
            return Err("use absolute broker token file".into());
        }
        tasks.push((name.clone(), path, 0i64));
    }
    if tasks.is_empty() {
        return Ok(());
    }
    let client = reqwest::blocking::Client::builder()
        .no_proxy()
        .redirect(reqwest::redirect::Policy::none())
        .timeout(Duration::from_secs(12))
        .user_agent("ac.zeo.harnessdoctor")
        .build()?;
    thread::spawn(move || loop {
        for (name, path, due) in &mut tasks {
            let at = now();
            if at < *due {
                continue;
            }
            let result = fetch(name, at, |after| {
                let secret = token(path).ok_or(at + 60)?;
                let reply = client
                    .post("https://api.github.com/graphql")
                    .bearer_auth(secret)
                    .json(&json!({"query":QUERY,"variables":{"owner":name,"after":after}}))
                    .send()
                    .map_err(|_| at + 120)?;
                if !reply.status().is_success() {
                    return Err(reply
                        .headers()
                        .get("x-ratelimit-reset")
                        .and_then(|v| v.to_str().ok()?.parse().ok())
                        .unwrap_or(at + 300));
                }
                let mut body = vec![];
                reply
                    .take(8_388_609)
                    .read_to_end(&mut body)
                    .map_err(|_| at + 300)?;
                if body.len() > 8_388_608 {
                    return Err(at + 300);
                }
                serde_json::from_slice(&body).map_err(|_| at + 300)
            });
            let mut b = feed.state.lock().unwrap();
            let entry = b.github.entry(name.clone()).or_insert_with(
                || json!({"Name":name,"At":0,"Repos":[],"Old":0,"Quiet":0,"OldSince":""}),
            );
            match result {
                Ok(v) => {
                    *entry = v;
                    *due = at + 300
                }
                Err(reset) => {
                    *due = reset.clamp(at + 60, at + 86400);
                    entry["Status"] = json!("Unavailable");
                    entry["Partial"] = json!(true);
                    entry["RetryAt"] = json!(*due)
                }
            }
        }
        thread::sleep(Duration::from_secs(10));
    });
    Ok(())
}
pub fn enrich(repos: &mut Value, owners: &std::collections::BTreeMap<String, Value>) {
    if owners.is_empty() {
        return;
    }
    let index: std::collections::HashMap<_, _> = owners
        .values()
        .flat_map(|o| {
            o["Repos"]
                .as_array()
                .into_iter()
                .flatten()
                .filter_map(move |r| Some((r["Name"].as_str()?.to_ascii_lowercase(), (r, o))))
        })
        .collect();
    for repo in repos["Repos"].as_array_mut().into_iter().flatten() {
        if let Some((r, o)) = repo["Slug"]
            .as_str()
            .and_then(|s| index.get(&s.to_ascii_lowercase()))
        {
            repo["Remote"] = r["Remote"].clone();
            repo["GitHubStatus"] = o["Status"].clone();
            for t in repo["Trees"].as_array_mut().into_iter().flatten() {
                t["RemoteBranch"] = t["Branch"].clone();
            }
        }
    }
}
#[test]
fn pr_ages() {
    let f: Value =
        serde_json::from_str(include_str!("../../../../contracts/v1/server/pr-ages.json")).unwrap();
    for c in f["cases"].as_array().unwrap() {
        let a = ages(
            c["total"].as_u64().unwrap(),
            c["read"].as_array().unwrap(),
            stamp(&f["at"]).unwrap(),
        );
        for (k, v) in [
            ("Old", "old"),
            ("OldSince", "since"),
            ("Quiet", "quiet"),
            ("More", "more"),
        ] {
            assert_eq!(a[k], c[v], "{}", c["name"])
        }
    }
}
#[test]
fn graphql_pages() {
    let row = json!({"nameWithOwner":"org/code","open":{"totalCount":0},"aged":{"nodes":[]}});
    let owner=fetch("org",50,|cursor|Ok(json!({"data":{"repositoryOwner":{"repositories":{"nodes":[row],"pageInfo":{"hasNextPage":cursor.is_null(),"endCursor":"next"}}}}}))).unwrap();
    assert_eq!(owner["Repos"].as_array().unwrap().len(), 2);
    let mut v = json!({"Repos":[{"Slug":"org/code","Trees":[]}]});
    enrich(&mut v, &[("org".to_string(), owner)].into());
    assert_eq!(v["Repos"][0]["Remote"]["Open"], 0);
    assert!(fetch("org", 50, |_| Ok(json!({"errors":[{}]}))).is_err());
}

/// A reader sees outstanding counts only. Never serialize the owner's response directly.
pub fn counts(o: &Value) -> Value {
    let mut summary = facts::subset(o, &["Status", "At", "Old", "Quiet", "Partial", "OldSince"]);
    summary["Owner"] = o["Name"].clone();
    summary["Repositories"] = Value::Array(
        o["Repos"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|r| {
                r["Old"].as_u64().unwrap_or(0) > 0
                    || r["Quiet"].as_u64().unwrap_or(0) > 0
                    || r["More"] == true
                    || r["AgeUnknown"] == true
            })
            .map(|r| {
                facts::subset(
                    r,
                    &[
                        "Name",
                        "Archived",
                        "Open",
                        "Old",
                        "Quiet",
                        "More",
                        "AgeUnknown",
                        "OldSince",
                    ],
                )
            })
            .collect(),
    );
    summary
}
#[test]
fn restricted_reader() {
    let owner = json!({"Name":"example","Status":"Read","Repos":[{"Name":"active","Open":5,"Old":2,"Title":"private"},{"Name":"clean","Old":0}],"Key":"private"});
    let safe = counts(&owner);
    assert_eq!(safe["Repositories"].as_array().unwrap().len(), 1);
    assert_eq!(safe["Repositories"][0]["Open"], 5);
    assert!(!safe.to_string().contains("private"));
}
