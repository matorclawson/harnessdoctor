//! The slow lane: the model runs on a worker of its own, fed by a map that keeps
//! one snapshot for each seat. The fast loop only puts a snapshot in and takes an
//! answer out; it never waits for the model. A newer snapshot of a seat replaces
//! an older one that has not been asked about yet, so the queue can never be
//! longer than the number of seats, however slow the model is.

use std::collections::{BTreeMap, VecDeque};
use std::sync::{Arc, Condvar, Mutex};
use std::thread::JoinHandle;

use crate::ollama;
use crate::prompt;
use crate::state::Verdict;
use crate::tier2::Truth;
use crate::watch::Model;

/// What the model is asked about one seat.
#[derive(Clone, Debug)]
pub struct Snapshot {
    pub seat: String,
    pub screen: String,
    pub truth: Truth,
    /// What git said when the seat's stretch of work began.
    pub before: Truth,
    /// The hash of the evidence this snapshot shows, and when it was taken.
    pub evidence: String,
    pub at: i64,
}

/// An answer, with the snapshot it is about.
#[derive(Clone, Debug)]
pub struct Answer {
    pub seat: String,
    pub evidence: String,
    pub at: i64,
    pub verdict: Verdict,
}

type Ask = Arc<dyn Fn(&Snapshot) -> Result<Verdict, String> + Send + Sync>;

#[derive(Default)]
struct Shared {
    /// By pane: the newest snapshot not yet asked about.
    pending: BTreeMap<String, Snapshot>,
    /// The panes in `pending`, in the order they first waited: the one that has
    /// waited longest is asked about next, and a replacement keeps its place.
    order: VecDeque<String>,
    /// By pane: an answer not yet taken.
    done: BTreeMap<String, Answer>,
    stop: bool,
    /// Snapshots a newer one replaced.
    replaced: u64,
}

pub struct Slow {
    /// When set, only these seats are ever put in the queue.
    only: Option<Vec<String>>,
    shared: Arc<(Mutex<Shared>, Condvar)>,
    worker: Option<JoinHandle<()>>,
}

impl Slow {
    /// A worker that asks the Ollama at `model`.
    pub fn start(model: Model) -> Slow {
        let only = model.jev.as_ref().map(|j| j.seats.clone());
        let mut slow = Slow::start_with(Arc::new(move |s: &Snapshot| {
            let nonce = prompt::fresh_nonce();
            match &model.jev {
                Some(jev) => crate::jev::ask(jev, &nonce, s, model.timeout),
                None => ollama::ask(&model.url, &model.model, &nonce, s, model.timeout),
            }
        }));
        slow.only = only;
        slow
    }

    /// A worker that asks with `ask`; the tests use it.
    pub fn start_with(ask: Ask) -> Slow {
        let shared = Arc::new((Mutex::new(Shared::default()), Condvar::new()));
        let inner = Arc::clone(&shared);
        let worker = std::thread::spawn(move || loop {
            let (key, snap) = {
                let (lock, cv) = &*inner;
                let mut g = lock.lock().unwrap();
                while g.pending.is_empty() && !g.stop {
                    g = cv.wait(g).unwrap();
                }
                if g.stop {
                    return;
                }
                let key = g.order.pop_front().unwrap();
                let snap = g.pending.remove(&key).unwrap();
                (key, snap)
            };
            match ask(&snap) {
                Ok(v) => {
                    let a = Answer {
                        seat: snap.seat.clone(),
                        evidence: snap.evidence.clone(),
                        at: snap.at,
                        verdict: v,
                    };
                    inner.0.lock().unwrap().done.insert(key, a);
                }
                Err(e) => eprintln!("hd-watch: the model gave no answer for {}: {e}", snap.seat),
            }
        });
        Slow {
            only: None,
            shared,
            worker: Some(worker),
        }
    }

    /// Puts a snapshot of a seat in, in place of an older one that is still waiting.
    pub fn submit(&self, key: &str, snap: Snapshot) {
        if self
            .only
            .as_ref()
            .is_some_and(|only| !only.contains(&snap.seat))
        {
            return;
        }
        let (lock, cv) = &*self.shared;
        let mut g = lock.lock().unwrap();
        if g.pending.insert(key.to_string(), snap).is_some() {
            g.replaced += 1;
        } else {
            g.order.push_back(key.to_string());
        }
        cv.notify_one();
    }

    /// The answer about a seat that has come in since it was last taken.
    pub fn take(&self, key: &str) -> Option<Answer> {
        self.shared.0.lock().unwrap().done.remove(key)
    }

    /// How many snapshots wait, and how many were replaced before being asked.
    pub fn backlog(&self) -> (usize, u64) {
        let g = self.shared.0.lock().unwrap();
        (g.pending.len(), g.replaced)
    }
}

impl Drop for Slow {
    fn drop(&mut self) {
        {
            let (lock, cv) = &*self.shared;
            lock.lock().unwrap().stop = true;
            cv.notify_all();
        }
        // The worker is not joined: it may be in a call to a model that is slow,
        // and leaving must not wait for it.
        drop(self.worker.take());
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::state::{Action, State};
    use std::sync::atomic::{AtomicUsize, Ordering};
    use std::time::{Duration, Instant};

    #[test]
    fn a_seat_that_was_not_named_never_enters_the_queue() {
        let asked = Arc::new(AtomicUsize::new(0));
        let n = Arc::clone(&asked);
        let mut slow = Slow::start_with(Arc::new(move |_| {
            n.fetch_add(1, Ordering::SeqCst);
            Err("no".into())
        }));
        slow.only = Some(vec!["named".into()]);
        slow.submit("%2", snap("other", "screen"));
        std::thread::sleep(Duration::from_millis(200));
        assert_eq!(asked.load(Ordering::SeqCst), 0);
        assert_eq!(slow.backlog(), (0, 0));
        slow.submit("%1", snap("named", "screen"));
        let start = Instant::now();
        while asked.load(Ordering::SeqCst) == 0 && start.elapsed() < Duration::from_secs(5) {
            std::thread::sleep(Duration::from_millis(20));
        }
        assert_eq!(asked.load(Ordering::SeqCst), 1);
    }

    fn snap(seat: &str, screen: &str) -> Snapshot {
        Snapshot {
            seat: seat.into(),
            screen: screen.into(),
            truth: Truth::default(),
            before: Truth::default(),
            evidence: String::new(),
            at: 0,
        }
    }

    fn wait_for<T>(mut f: impl FnMut() -> Option<T>) -> T {
        let end = Instant::now() + Duration::from_secs(5);
        loop {
            if let Some(v) = f() {
                return v;
            }
            assert!(Instant::now() < end, "timed out");
            std::thread::sleep(Duration::from_millis(5));
        }
    }

    #[test]
    fn a_high_pane_is_asked_about_though_low_ones_keep_arriving() {
        let asked = Arc::new(Mutex::new(Vec::<String>::new()));
        let log = Arc::clone(&asked);
        let slow = Slow::start_with(Arc::new(move |s: &Snapshot| {
            std::thread::sleep(Duration::from_millis(20));
            log.lock().unwrap().push(s.seat.clone());
            Ok(Verdict::new(State::Progressing, Action::None, ""))
        }));
        slow.submit("%9", snap("high", "x"));
        // The low panes are submitted again each time the worker has taken one.
        let end = Instant::now() + Duration::from_secs(5);
        let mut n = 0;
        while !asked.lock().unwrap().iter().any(|s| s == "high") {
            assert!(Instant::now() < end, "the high pane was starved");
            for k in ["%1", "%2", "%3"] {
                slow.submit(k, snap(k, &n.to_string()));
            }
            n += 1;
            std::thread::sleep(Duration::from_millis(5));
        }
    }

    #[test]
    fn submitting_does_not_wait_for_the_model() {
        let slow = Slow::start_with(Arc::new(|_| {
            std::thread::sleep(Duration::from_millis(500));
            Ok(Verdict::new(State::Progressing, Action::None, ""))
        }));
        let t = Instant::now();
        for i in 0..50 {
            slow.submit(&format!("%{i}"), snap("s", "x"));
        }
        assert!(
            t.elapsed() < Duration::from_millis(100),
            "{:?}",
            t.elapsed()
        );
        assert!(slow.take("%0").is_none());
    }

    #[test]
    fn a_newer_snapshot_of_a_seat_replaces_an_older_one() {
        let asked = Arc::new(Mutex::new(Vec::<String>::new()));
        let log = Arc::clone(&asked);
        let gate = Arc::new(Mutex::new(()));
        let held = gate.lock().unwrap(); // the worker's first call waits here
        let g2 = Arc::clone(&gate);
        let slow = Slow::start_with(Arc::new(move |s: &Snapshot| {
            let _wait = g2.lock().unwrap();
            log.lock().unwrap().push(s.screen.clone());
            Ok(Verdict::new(State::Progressing, Action::None, ""))
        }));
        slow.submit("%1", snap("a", "first"));
        wait_for(|| (slow.backlog().0 == 0).then_some(())); // taken by the worker, now blocked
        slow.submit("%2", snap("b", "old"));
        slow.submit("%2", snap("b", "newer"));
        slow.submit("%2", snap("b", "newest"));
        assert_eq!(
            slow.backlog(),
            (1, 2),
            "one waiting for the seat, two replaced"
        );
        drop(held);
        wait_for(|| slow.take("%2"));
        let asked = asked.lock().unwrap().clone();
        assert_eq!(asked, vec!["first".to_string(), "newest".to_string()]);
    }

    #[test]
    fn the_queue_never_holds_more_than_one_snapshot_for_each_seat() {
        let calls = Arc::new(AtomicUsize::new(0));
        let c = Arc::clone(&calls);
        let slow = Slow::start_with(Arc::new(move |_| {
            c.fetch_add(1, Ordering::SeqCst);
            std::thread::sleep(Duration::from_millis(200));
            Ok(Verdict::new(State::Progressing, Action::None, ""))
        }));
        for round in 0..200 {
            for seat in 0..10 {
                slow.submit(&format!("%{seat}"), snap("s", &round.to_string()));
            }
        }
        assert!(slow.backlog().0 <= 10);
    }

    #[test]
    fn an_answer_is_taken_once() {
        let slow = Slow::start_with(Arc::new(|_| {
            Ok(Verdict::new(State::IdleClean, Action::None, "x"))
        }));
        slow.submit("%1", snap("a", "x"));
        let v = wait_for(|| slow.take("%1")).verdict;
        assert_eq!(v.state, State::IdleClean);
        assert!(slow.take("%1").is_none());
    }

    #[test]
    fn a_failed_call_leaves_no_answer_and_does_not_stop_the_worker() {
        let n = Arc::new(AtomicUsize::new(0));
        let c = Arc::clone(&n);
        let slow = Slow::start_with(Arc::new(move |_| {
            if c.fetch_add(1, Ordering::SeqCst) == 0 {
                Err("down".into())
            } else {
                Ok(Verdict::new(State::Progressing, Action::None, ""))
            }
        }));
        slow.submit("%1", snap("a", "x"));
        wait_for(|| (n.load(Ordering::SeqCst) == 1).then_some(()));
        assert!(slow.take("%1").is_none());
        slow.submit("%1", snap("a", "y"));
        assert_eq!(
            wait_for(|| slow.take("%1")).verdict.state,
            State::Progressing
        );
    }
}
