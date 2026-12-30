use super::*;
use std::collections::{BTreeMap, BTreeSet, HashMap, HashSet};
pub fn counts(branches: &[Value], base: &str) -> Value {
    let own = base
        .trim_start_matches("refs/remotes/")
        .split_once('/')
        .map(|(_, s)| s);
    let (mut merged, mut pushed, mut unpushed, mut unknown) = (0, 0, 0, 0);
    for b in branches {
        if !base.is_empty() && b["merged"] == true {
            if b["name"].as_str() != own {
                merged += 1
            }
        } else {
            match b["unpushed"].as_u64() {
                Some(0) => pushed += 1,
                Some(_) => unpushed += 1,
                None => unknown += 1,
            }
        }
    }
    json!({"branches":branches.len(),"merged":merged,"pushed":pushed,"unpushed":unpushed,"uncounted":unknown})
}
pub fn reachable(listing: &str, heads: &[&str]) -> Option<HashMap<String, usize>> {
    // Intern once. Derive the order independently so reordered input is safe.
    let mut names = HashMap::new();
    let mut edges = Vec::new();
    for line in listing.lines() {
        let mut f = line.split_ascii_whitespace();
        if edges.len() >= 50000 || names.insert(f.next()?, edges.len()).is_some() {
            return None;
        }
        edges.push(f.collect::<Vec<_>>());
    }
    let mut children = vec![0usize; edges.len()];
    let parents: Vec<Vec<usize>> = edges
        .into_iter()
        .map(|row| {
            row.into_iter()
                .filter_map(|p| names.get(p).copied())
                .inspect(|i| children[*i] += 1)
                .collect()
        })
        .collect();
    let mut order = children
        .iter()
        .enumerate()
        .filter_map(|(i, &n)| (n == 0).then_some(i))
        .collect::<Vec<_>>();
    for i in 0..parents.len() {
        let v = *order.get(i)?;
        for &p in &parents[v] {
            children[p] -= 1;
            if children[p] == 0 {
                order.push(p)
            }
        }
    }
    let mut seen = HashSet::new();
    let unique = heads
        .iter()
        .copied()
        .filter(|h| seen.insert(*h))
        .collect::<Vec<_>>();
    let mut result = HashMap::new();
    for chunk in unique.chunks(64) {
        let mut bits = vec![0u64; order.len()];
        for (i, &h) in chunk.iter().enumerate() {
            if let Some(&v) = names.get(h) {
                bits[v] |= 1 << i
            }
        }
        // Bit-sliced counters count each commit exactly once even through diamonds.
        let mut planes = [0u64; 16];
        for &v in &order {
            let mut carry = bits[v];
            if carry == 0 {
                continue;
            }
            for &p in &parents[v] {
                bits[p] |= carry
            }
            for layer in &mut planes {
                let next = *layer & carry;
                *layer ^= carry;
                carry = next;
                if carry == 0 {
                    break;
                }
            }
        }
        for (i, &h) in chunk.iter().enumerate() {
            let count = planes
                .iter()
                .rev()
                .fold(0usize, |n, v| 2 * n + ((v >> i) & 1) as usize);
            result.insert(h.to_owned(), count);
        }
    }
    Some(result)
}
#[test]
fn stacked_histories() {
    let listing = (1..=25000)
        .map(|i| format!("c{} c{}\n", i, i - 1))
        .collect::<String>();
    let tips = (24801..=25000).map(|i| format!("c{i}")).collect::<Vec<_>>();
    let result = reachable(
        &listing,
        &tips.iter().map(String::as_str).collect::<Vec<_>>(),
    )
    .unwrap();
    for (i, h) in tips.iter().enumerate() {
        assert_eq!(result[h], 24801 + i)
    }
    assert!(reachable("a b\nb a", &["a"]).is_none());
}
pub fn chart(chart: &Value, rows: &[Value]) -> Vec<Value> {
    let mut list = vec![];
    for item in chart["seats"].as_array().into_iter().flatten() {
        let names: Vec<_> = [
            &item["seat_id"],
            &item["name"],
            &item["desired_tmux"],
            &item["desired_tmux"]["session"],
        ]
        .into_iter()
        .filter_map(Value::as_str)
        .filter(|s| {
            !s.is_empty()
                && s.len() <= 128
                && s.bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b"._-".contains(&b))
        })
        .collect();
        let Some(first) = names.first() else { continue };
        let found = rows.iter().find(|r| {
            names
                .iter()
                .any(|n| r["id"] == *n || r["name"] == *n || r["session"] == *n)
        });
        list.push(json!({"id":found.map(|v|v["id"].clone()).unwrap_or(json!(first)),"folder":item["desired_folder"].as_str().unwrap_or(""),"chartOnly":found.is_none()}))
    }
    list
}
pub fn named(path: &str, rows: &[Value]) -> Option<String> {
    let parts: Vec<_> = path.split('/').collect();
    let mut best = None;
    let mut size = 0;
    for r in rows {
        for name in [&r["id"], &r["name"]].into_iter().filter_map(Value::as_str) {
            if name.len() > size
                && parts.windows(2).any(|p| {
                    matches!(p[0], "worktrees" | "work")
                        && (p[1] == name
                            || p[1].strip_prefix(name).is_some_and(|v| v.starts_with('-')))
                })
            {
                size = name.len();
                best = r["id"].as_str().map(str::to_owned)
            }
        }
    }
    best
}
pub fn project<'a>(name: &str, repos: impl Iterator<Item = &'a str>) -> Option<&'a str> {
    let mut matches = repos.filter(|r| {
        !name.is_empty()
            && r.rsplit('/')
                .next()
                .is_some_and(|s| s.eq_ignore_ascii_case(name))
    });
    let first = matches.next()?;
    matches.next().is_none().then_some(first)
}
#[derive(Default)]
pub struct Worked(BTreeMap<String, BTreeMap<String, BTreeSet<String>>>);
impl Worked {
    pub fn note(&mut self, device: &str, report: &[Value]) {
        let mut old = self.0.remove(device).unwrap_or_default();
        let mut new = BTreeMap::new();
        for r in report {
            let Some(id) = r["id"].as_str() else { continue };
            let mut names = old.remove(id).unwrap_or_default();
            for key in ["owners", "sessions"] {
                for n in r[key]
                    .as_array()
                    .into_iter()
                    .flatten()
                    .filter_map(Value::as_str)
                    .take(512)
                {
                    if names.len() < 512 {
                        names.insert(n.into());
                    }
                }
            }
            new.insert(id.to_owned(), names);
        }
        if !new.is_empty() {
            self.0.insert(device.to_owned(), new);
        }
    }
    pub fn all(&self) -> BTreeMap<String, BTreeSet<String>> {
        let mut map = BTreeMap::<String, BTreeSet<String>>::new();
        for device in self.0.values() {
            for (repo, names) in device {
                map.entry(repo.clone()).or_default().extend(names.clone());
            }
        }
        map
    }
    pub fn apply(&mut self, repos: &mut Value) {
        let mut reports = BTreeMap::<String, Vec<Value>>::new();
        for r in repos["Repos"].as_array().into_iter().flatten() {
            let key = r["Host"].as_str().unwrap_or("local").to_owned();
            let names: Vec<_> = r["Trees"]
                .as_array()
                .into_iter()
                .flatten()
                .flat_map(|t| t["Sessions"].as_array().into_iter().flatten())
                .collect();
            reports
                .entry(key)
                .or_default()
                .push(json!({"id":r["ID"],"owners":r["Owners"],"sessions":names}));
        }
        self.0.retain(|k, _| reports.contains_key(k));
        for (key, rows) in reports {
            self.note(&key, &rows)
        }
        let all = self.all();
        for r in repos["Repos"].as_array_mut().into_iter().flatten() {
            if let Some(names) = r["ID"].as_str().and_then(|s| all.get(s)) {
                r["Worked"] = json!(names);
            }
        }
    }
}
#[test]
fn repo_summary() {
    let c: Value = serde_json::from_str(include_str!(
        "../../../../contracts/v1/collector/repo-summary.json"
    ))
    .unwrap();
    for x in c["counts"].as_array().unwrap() {
        assert_eq!(
            counts(
                x["branches"].as_array().unwrap(),
                x["base"].as_str().unwrap()
            ),
            x["expect"]
        )
    }
    for x in c["reachable"].as_array().unwrap() {
        let heads = x["heads"]
            .as_array()
            .unwrap()
            .iter()
            .map(|s| s.as_str().unwrap())
            .collect::<Vec<_>>();
        assert_eq!(
            json!(reachable(x["listing"].as_str().unwrap(), &heads).unwrap()),
            x["expect"]
        )
    }
    for x in c["chart"].as_array().unwrap() {
        let rows = x["rows"]
            .as_array()
            .unwrap()
            .iter()
            .map(|id| json!({"id":id}))
            .collect::<Vec<_>>();
        assert_eq!(json!(chart(&x["chart"], &rows)), x["expect"])
    }
}
#[test]
fn repo_harnesses() {
    let c: Value = serde_json::from_str(include_str!(
        "../../../../contracts/v1/collector/repo-harnesses.json"
    ))
    .unwrap();
    for x in c["worktree"]["cases"].as_array().unwrap() {
        assert_eq!(
            named(
                x["path"].as_str().unwrap(),
                c["worktree"]["rows"].as_array().unwrap()
            )
            .unwrap_or_default(),
            x["expect"]
        )
    }
    for x in c["project"]["cases"].as_array().unwrap() {
        assert_eq!(
            project(
                x["project"].as_str().unwrap(),
                c["project"]["repos"]
                    .as_array()
                    .unwrap()
                    .iter()
                    .filter_map(Value::as_str)
            )
            .unwrap_or(""),
            x["expect"]
        )
    }
    for x in c["worked"].as_array().unwrap() {
        let mut w = Worked::default();
        for step in x["steps"].as_array().unwrap() {
            w.note(
                step["device"].as_str().unwrap(),
                step["report"].as_array().map_or(&[], Vec::as_slice),
            );
            assert_eq!(
                json!(w.all()),
                json!(
                    serde_json::from_value::<BTreeMap<String, BTreeSet<String>>>(
                        step["expect"].clone()
                    )
                    .unwrap()
                )
            );
        }
    }
}
