//! `contracts/v1/collector/mail.json`: mail counts. The Go program runs the same
//! file, and also the state each seat's counts give it, which is not ported.

mod json;

use harnessdoctor_census::mail::parse;

#[test]
fn mail_counts() {
    let path = format!(
        "{}/../../../contracts/v1/collector/mail.json",
        env!("CARGO_MANIFEST_DIR")
    );
    let source = std::fs::read_to_string(&path).unwrap_or_else(|e| panic!("{path}: {e}"));
    let cases = json::parse(&source);
    assert!(!cases.list().is_empty());
    for case in cases.list() {
        let name = case["name"].text();
        let got = parse(case["answer"].text().as_bytes());
        assert_eq!(got.is_none(), case["rejected"].flag(), "{name}");
        let Some(got) = got else { continue };
        let seats = case["seats"].object();
        assert_eq!(got.mailboxes.len(), seats.len(), "{name}");
        for (seat, want) in seats {
            let mail = got.mailboxes[seat];
            assert_eq!(
                (mail.unread, mail.pending, mail.oldest),
                (
                    want["Unread"].number(),
                    want["Pending"].number(),
                    want["Oldest"].number()
                ),
                "{name}: {seat}"
            );
        }
    }
}
