use std::{fs, path::Path};
fn add(root: &Path, dir: &Path, code: &mut String) {
    let mut paths: Vec<_> = fs::read_dir(dir)
        .expect("build the Next export with make web first")
        .map(|entry| entry.unwrap().path())
        .collect();
    // Directory order differs between file systems.
    paths.sort();
    for path in paths {
        if path.is_dir() {
            add(root, &path, code);
            continue;
        }
        let name = path.strip_prefix(root).unwrap().to_str().unwrap();
        let kind = match path.extension().and_then(|s| s.to_str()) {
            Some("js") => "text/javascript",
            Some("css") => "text/css",
            Some("svg") => "image/svg+xml",
            Some("woff2") => "font/woff2",
            Some("png") => "image/png",
            Some("webp") => "image/webp",
            Some("ico") => "image/x-icon",
            Some("html") if name == "sessions/index.html" => "text/html; charset=utf-8",
            _ => continue,
        };
        code.push_str(&format!(
            "\"/{name}\" => Some(({kind:?},include_bytes!({:?}))),\n",
            path.canonicalize().unwrap()
        ));
    }
}
fn main() {
    let root = Path::new("../../../web/out");
    println!("cargo:rerun-if-changed={}", root.display());
    let mut code = String::from("fn asset(p:&str)->Option<(&'static str,&'static [u8])>{match p {");
    add(root, root, &mut code);
    code.push_str("_=>None}}");
    fs::write(
        Path::new(&std::env::var("OUT_DIR").unwrap()).join("assets.rs"),
        code,
    )
    .unwrap();
}
