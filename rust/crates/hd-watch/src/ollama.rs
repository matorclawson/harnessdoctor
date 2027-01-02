//! A minimal HTTP/1.1 client for one call: `POST /api/chat` to a local Ollama
//! over plain TCP. No TLS and no outside crates; the URL is a tailnet or
//! loopback one.

use std::io::{Read, Write};
use std::net::{TcpStream, ToSocketAddrs};
use std::time::{Duration, Instant};

/// The most of an answer that is kept.
const MAX_REPLY: usize = 1 << 20;

use crate::json::Json;
use crate::prompt;
use crate::slow::Snapshot;
use crate::state::Verdict;

/// `http://host:port` split into where to connect and what to send as Host.
pub fn split_url(url: &str) -> Result<(String, u16), String> {
    let rest = url
        .strip_prefix("http://")
        .ok_or("only http:// URLs are supported")?;
    let authority = rest.split('/').next().unwrap_or_default();
    if authority.is_empty() {
        return Err("the URL has no host".into());
    }
    if authority.contains('@') || authority.contains('[') || authority.contains(']') {
        return Err("the URL may not hold a user name or an IPv6 address; use a host name or an IPv4 address".into());
    }
    match authority.rsplit_once(':') {
        Some((h, p)) if !h.is_empty() => Ok((
            h.to_string(),
            p.parse().map_err(|_| "the port is not a number")?,
        )),
        _ => Ok((authority.to_string(), 80)),
    }
}

/// The body of a chunked HTTP message, joined.
pub fn dechunk(mut b: &[u8]) -> Option<Vec<u8>> {
    let mut out = Vec::new();
    loop {
        let eol = b.windows(2).position(|w| w == b"\r\n")?;
        let size = usize::from_str_radix(
            std::str::from_utf8(&b[..eol])
                .ok()?
                .split(';')
                .next()?
                .trim(),
            16,
        )
        .ok()?;
        b = &b[eol + 2..];
        if size == 0 {
            return Some(out);
        }
        out.extend_from_slice(b.get(..size)?);
        b = b.get(size + 2..)?;
    }
}

/// Posts a JSON body and returns the status and the body of the answer.
pub fn post(url: &str, path: &str, body: &str, timeout: Duration) -> Result<(u16, String), String> {
    // One deadline for the whole exchange: name lookup, connecting, sending and
    // the answer.
    let deadline = Instant::now() + timeout;
    let left = || deadline.saturating_duration_since(Instant::now());
    let (host, port) = split_url(url)?;
    // Name lookup has no timeout of its own, so it runs on a thread that is
    // given up on at the deadline.
    // At most a few lookups are ever in flight: lookups that hang are not added
    // to without end, so threads cannot pile up behind a bad resolver.
    static LOOKING: std::sync::atomic::AtomicUsize = std::sync::atomic::AtomicUsize::new(0);
    const MAX_LOOKUPS: usize = 8;
    let addr = {
        if LOOKING.fetch_add(1, std::sync::atomic::Ordering::SeqCst) >= MAX_LOOKUPS {
            LOOKING.fetch_sub(1, std::sync::atomic::Ordering::SeqCst);
            return Err(format!("{host}: earlier name lookups have not finished"));
        }
        let (tx, rx) = std::sync::mpsc::channel();
        let h = host.clone();
        std::thread::spawn(move || {
            let r = (h.as_str(), port)
                .to_socket_addrs()
                .map(|mut a| a.next())
                .map_err(|e| e.to_string());
            LOOKING.fetch_sub(1, std::sync::atomic::Ordering::SeqCst);
            let _ = tx.send(r);
        });
        match rx.recv_timeout(left()) {
            Ok(Ok(Some(a))) => a,
            Ok(Ok(None)) => return Err("no address".into()),
            Ok(Err(e)) => return Err(format!("{host}: {e}")),
            Err(_) => return Err(format!("{host}: the name did not resolve in time")),
        }
    };
    if left().is_zero() {
        return Err("the model server did not answer in time".into());
    }
    let mut s =
        TcpStream::connect_timeout(&addr, left()).map_err(|e| format!("{host}:{port}: {e}"))?;
    s.set_write_timeout(Some(left().max(Duration::from_millis(1))))
        .map_err(|e| e.to_string())?;
    let request = format!(
        "POST {path} HTTP/1.1\r\nHost: {host}:{port}\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{body}",
        body.len()
    );
    // Written in pieces, each with only what is left of the one deadline, so that a
    // peer that takes a few bytes at a time cannot hold the call past it.
    let mut sent = 0;
    while sent < request.len() {
        let rest = left();
        if rest.is_zero() {
            return Err("the model server did not take the request in time".into());
        }
        s.set_write_timeout(Some(rest)).map_err(|e| e.to_string())?;
        match s.write(&request.as_bytes()[sent..]) {
            Ok(0) => return Err("the model server closed the connection".into()),
            Ok(n) => sent += n,
            Err(e) if e.kind() == std::io::ErrorKind::Interrupted => {}
            Err(e) => return Err(e.to_string()),
        }
    }
    // A limit on how much of the answer is kept.
    let mut raw = Vec::new();
    let mut buf = [0u8; 8192];
    loop {
        let left = deadline.saturating_duration_since(Instant::now());
        if left.is_zero() {
            return Err("the model server did not finish answering in time".into());
        }
        s.set_read_timeout(Some(left)).map_err(|e| e.to_string())?;
        match s.read(&mut buf) {
            Err(e) if e.kind() == std::io::ErrorKind::Interrupted => continue,
            Ok(0) => break,
            Ok(n) => {
                raw.extend_from_slice(&buf[..n]);
                if raw.len() > MAX_REPLY {
                    return Err("the model server's answer is too long".into());
                }
            }
            Err(e)
                if matches!(
                    e.kind(),
                    std::io::ErrorKind::WouldBlock | std::io::ErrorKind::TimedOut
                ) =>
            {
                return Err("the model server did not finish answering in time".into());
            }
            Err(e) => return Err(e.to_string()),
        }
    }
    let split = raw
        .windows(4)
        .position(|w| w == b"\r\n\r\n")
        .ok_or("no header in the reply")?;
    let head = String::from_utf8_lossy(&raw[..split]).to_lowercase();
    let status: u16 = head
        .split_whitespace()
        .nth(1)
        .and_then(|c| c.parse().ok())
        .ok_or("no status in the reply")?;
    let payload = &raw[split + 4..];
    let bytes = if head.contains("transfer-encoding: chunked") {
        dechunk(payload).ok_or("a chunked reply that does not end")?
    } else {
        payload.to_vec()
    };
    Ok((status, String::from_utf8_lossy(&bytes).into_owned()))
}

/// Asks the model about one seat. The nonce is the tick's own.
pub fn ask(
    url: &str,
    model: &str,
    nonce: &str,
    q: &Snapshot,
    timeout: Duration,
) -> Result<Verdict, String> {
    let body = prompt::request(model, nonce, &q.seat, &q.screen, &q.truth, &q.before).encode();
    let (status, reply) = post(url, "/api/chat", &body, timeout)?;
    if status != 200 {
        let why = crate::json::parse(&reply)
            .and_then(|j| j.get("error").and_then(Json::str).map(str::to_string))
            .unwrap_or_default();
        return Err(format!("the model server answered {status} {why}"));
    }
    prompt::parse_reply(&reply)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::state::{Action, State};
    use crate::tier2::Truth;
    use std::net::TcpListener;

    fn q(seat: &str, screen: &str) -> Snapshot {
        Snapshot {
            seat: seat.into(),
            screen: screen.into(),
            truth: Truth::default(),
            before: Truth::default(),
            evidence: String::new(),
            at: 0,
        }
    }

    #[test]
    fn urls_split() {
        assert_eq!(
            split_url("http://100.97.44.75:11434").unwrap(),
            ("100.97.44.75".into(), 11434)
        );
        assert_eq!(
            split_url("http://host.example/x").unwrap(),
            ("host.example".into(), 80)
        );
        assert!(split_url("https://x:1").is_err());
        assert!(split_url("http://").is_err());
        assert!(split_url("http://h:port").is_err());
        assert!(split_url("http://user:pw@host:1").is_err());
        assert!(split_url("http://[::1]:11434").is_err());
    }

    #[test]
    fn chunks_are_joined() {
        assert_eq!(
            dechunk(b"4\r\nWiki\r\n5\r\npedia\r\n0\r\n\r\n").unwrap(),
            b"Wikipedia"
        );
        assert_eq!(dechunk(b"3;ext\r\nabc\r\n0\r\n\r\n").unwrap(), b"abc");
        assert!(dechunk(b"4\r\nWi").is_none());
        assert!(dechunk(b"zz\r\n").is_none());
    }

    /// A one-shot server that answers with `reply` and sends back what it was asked.
    fn serve(reply: String) -> (String, std::thread::JoinHandle<String>) {
        let l = TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}", l.local_addr().unwrap());
        let h = std::thread::spawn(move || {
            let (mut c, _) = l.accept().unwrap();
            let mut got = Vec::new();
            let mut buf = [0u8; 4096];
            loop {
                let n = c.read(&mut buf).unwrap();
                got.extend_from_slice(&buf[..n]);
                let text = String::from_utf8_lossy(&got).into_owned();
                if let Some(i) = text.find("\r\n\r\n") {
                    let len: usize = text[..i]
                        .to_lowercase()
                        .lines()
                        .find_map(|l| {
                            l.strip_prefix("content-length: ")
                                .and_then(|v| v.trim().parse().ok())
                        })
                        .unwrap_or(0);
                    if got.len() >= i + 4 + len {
                        break;
                    }
                }
            }
            c.write_all(reply.as_bytes()).unwrap();
            String::from_utf8_lossy(&got).into_owned()
        });
        (url, h)
    }

    fn answer(state: &str) -> String {
        let content = format!(
            r#"{{"state":"{state}","claim_matches_evidence":true,"blocker":"","recommended_action":"NONE"}}"#
        );
        Json::Obj(vec![(
            "message".into(),
            Json::Obj(vec![("content".into(), Json::Str(content))]),
        )])
        .encode()
    }

    #[test]
    fn a_question_goes_out_and_an_answer_comes_back() {
        let body = answer("PROGRESSING");
        let (url, server) = serve(format!(
            "HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n{body}",
            body.len()
        ));
        let v = ask(
            &url,
            "qwen3.8",
            "n0nce",
            &q("alpha", "screen text"),
            Duration::from_secs(5),
        )
        .unwrap();
        assert_eq!((v.state, v.action), (State::Progressing, Action::None));
        let seen = server.join().unwrap();
        assert!(seen.starts_with("POST /api/chat HTTP/1.1"));
        assert!(seen.contains("BEGIN_UNTRUSTED_SCREEN_n0nce") && seen.contains(r#""think":false"#));
    }

    #[test]
    fn a_chunked_answer_is_read() {
        let body = answer("IDLE_CLEAN");
        let (a, b) = body.split_at(10);
        let chunked = format!("{:x}\r\n{a}\r\n{:x}\r\n{b}\r\n0\r\n\r\n", a.len(), b.len());
        let (url, server) = serve(format!(
            "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n{chunked}"
        ));
        let v = ask(&url, "m", "n", &q("s", "x"), Duration::from_secs(5)).unwrap();
        assert_eq!(v.state, State::IdleClean);
        server.join().unwrap();
    }

    #[test]
    fn an_error_status_is_an_error() {
        let body = r#"{"error":"model not found"}"#;
        let (url, server) = serve(format!(
            "HTTP/1.1 404 Not Found\r\nContent-Length: {}\r\n\r\n{body}",
            body.len()
        ));
        let e = ask(&url, "m", "n", &q("s", "x"), Duration::from_secs(5)).unwrap_err();
        assert!(e.contains("404") && e.contains("model not found"), "{e}");
        server.join().unwrap();
    }

    #[test]
    fn a_server_that_trickles_is_given_up_on_at_the_deadline() {
        let l = TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}", l.local_addr().unwrap());
        let h = std::thread::spawn(move || {
            let (mut c, _) = l.accept().unwrap();
            let mut buf = [0u8; 4096];
            let _ = c.read(&mut buf);
            let _ = c.write_all(b"HTTP/1.1 200 OK\r\nContent-Length: 100000\r\n\r\n");
            // It trickles for 30 seconds if it is not given up on. What the test proves
            // is that the client stops at its deadline, with the error saying so, and
            // does not read the whole stream: it returns within 15 seconds, half what
            // the stream would take, with room for a loaded host. It does not prove
            // how near to the 1 second deadline the client returns.
            for _ in 0..300 {
                if c.write_all(b"x").is_err() {
                    break;
                }
                std::thread::sleep(Duration::from_millis(100));
            }
        });
        let t = Instant::now();
        let e = ask(&url, "m", "n", &q("s", "x"), Duration::from_secs(1)).unwrap_err();
        assert!(t.elapsed() < Duration::from_secs(15), "{:?}", t.elapsed());
        assert!(e.contains("in time"), "{e}");
        let _ = h.join();
    }

    #[test]
    fn an_answer_that_is_too_long_is_refused() {
        let body = "y".repeat(MAX_REPLY + 10);
        let (url, server) = serve(format!(
            "HTTP/1.1 200 OK\r\nContent-Length: {}\r\n\r\n{body}",
            body.len()
        ));
        let e = ask(&url, "m", "n", &q("s", "x"), Duration::from_secs(5)).unwrap_err();
        assert!(e.contains("too long"), "{e}");
        let _ = server.join();
    }

    #[test]
    fn a_server_that_is_not_there_is_an_error_not_a_hang() {
        let l = TcpListener::bind("127.0.0.1:0").unwrap();
        let url = format!("http://{}", l.local_addr().unwrap());
        drop(l);
        assert!(ask(&url, "m", "n", &q("s", "x"), Duration::from_millis(500)).is_err());
    }
}
