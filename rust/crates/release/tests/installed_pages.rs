#[test]
fn installed_pages() {
    let web = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../../../web/out");
    for page in [
        "sessions",
        "session-detail",
        "repositories",
        "repository-detail",
        "worktree-detail",
        "settings",
        "start",
    ] {
        let html = std::fs::read_to_string(web.join(page).join("index.html")).unwrap();
        assert!(html.contains("<!--HD_DOCUMENT-->"));
        for path in html.split('"').filter(|s| s.starts_with("/_next/static/")) {
            let path = path.trim_end_matches(char::from(92));
            assert!(web.join(&path[1..]).is_file(), "{path}");
        }
    }
    for file in [
        "nav-icons.svg",
        "brand/greeting.webp",
        "brand/searching.webp",
        "mark.svg",
        "fonts/instrument-sans-latin.woff2",
    ] {
        assert!(web.join(file).is_file())
    }
}
