//! The few regular expressions the activity line needs, matched the way Go's
//! `regexp` does (leftmost-first, in time linear in the text) and with no outside
//! crate. It reads the subset those patterns use: literals, `.`, classes,
//! `\b \s \S \d`, groups, `|`, `? * +`, `{n} {n,} {n,m}` and a leading `(?i)`.

#[derive(Clone, Debug)]
struct Set {
    negated: bool,
    fold: bool,
    ranges: Vec<(char, char)>,
}

impl Set {
    fn has(&self, c: char) -> bool {
        self.ranges.iter().any(|&(a, b)| a <= c && c <= b)
    }

    fn hit(&self, c: char) -> bool {
        let mut found = self.has(c);
        if self.fold && !found {
            // Go folds by Unicode simple folding: for ASCII letters that adds
            // the other case, and U+017F and U+212A.
            found = match c {
                'a'..='z' => self.has(c.to_ascii_uppercase()),
                'A'..='Z' => self.has(c.to_ascii_lowercase()),
                '\u{17f}' => self.has('s') || self.has('S'),
                '\u{212a}' => self.has('k') || self.has('K'),
                _ => false,
            };
        }
        found != self.negated
    }
}

#[derive(Clone, Debug)]
enum Node {
    Set(Set),
    Boundary,
    Cat(Vec<Node>),
    Alt(Vec<Node>),
    Rep(Box<Node>, u32, Option<u32>),
}

#[derive(Clone, Debug)]
enum Inst {
    Char(Set),
    Boundary,
    Split(usize, usize),
    Jmp(usize),
    Match,
}

pub(crate) struct Regex {
    prog: Vec<Inst>,
}

struct Parser<'a> {
    p: &'a [char],
    at: usize,
    fold: bool,
}

const SPACE: [(char, char); 3] = [('\t', '\n'), ('\x0c', '\r'), (' ', ' ')];

impl Parser<'_> {
    fn peek(&self) -> Option<char> {
        self.p.get(self.at).copied()
    }

    fn alt(&mut self) -> Node {
        let mut arms = vec![self.cat()];
        while self.peek() == Some('|') {
            self.at += 1;
            arms.push(self.cat());
        }
        if arms.len() == 1 {
            arms.pop().unwrap()
        } else {
            Node::Alt(arms)
        }
    }

    fn cat(&mut self) -> Node {
        let mut parts = Vec::new();
        while let Some(c) = self.peek() {
            if c == '|' || c == ')' {
                break;
            }
            let atom = self.atom();
            parts.push(self.repeat(atom));
        }
        Node::Cat(parts)
    }

    fn number(&mut self) -> u32 {
        let mut n = 0;
        while let Some(d) = self.peek().and_then(|c| c.to_digit(10)) {
            n = n * 10 + d;
            self.at += 1;
        }
        n
    }

    fn repeat(&mut self, atom: Node) -> Node {
        let (min, max) = match self.peek() {
            Some('?') => (0, Some(1)),
            Some('*') => (0, None),
            Some('+') => (1, None),
            Some('{') => {
                self.at += 1;
                let min = self.number();
                let max = if self.peek() == Some(',') {
                    self.at += 1;
                    if self.peek() == Some('}') {
                        None
                    } else {
                        Some(self.number())
                    }
                } else {
                    Some(min)
                };
                assert_eq!(self.peek(), Some('}'), "bad repeat");
                (min, max)
            }
            _ => return atom,
        };
        self.at += 1;
        Node::Rep(Box::new(atom), min, max)
    }

    fn literal(&self, c: char) -> Node {
        Node::Set(Set {
            negated: false,
            fold: self.fold,
            ranges: vec![(c, c)],
        })
    }

    fn atom(&mut self) -> Node {
        let c = self.peek().expect("atom");
        self.at += 1;
        match c {
            '(' => {
                if self.p[self.at..].starts_with(&['?', ':']) {
                    self.at += 2;
                }
                let inner = self.alt();
                assert_eq!(self.peek(), Some(')'), "unclosed group");
                self.at += 1;
                inner
            }
            '[' => self.class(),
            '.' => Node::Set(Set {
                negated: true,
                fold: false,
                ranges: vec![('\n', '\n')],
            }),
            '\\' => {
                let e = self.peek().expect("escape");
                self.at += 1;
                match e {
                    'b' => Node::Boundary,
                    's' => Node::Set(Set {
                        negated: false,
                        fold: false,
                        ranges: SPACE.to_vec(),
                    }),
                    'S' => Node::Set(Set {
                        negated: true,
                        fold: false,
                        ranges: SPACE.to_vec(),
                    }),
                    'd' => Node::Set(Set {
                        negated: false,
                        fold: false,
                        ranges: vec![('0', '9')],
                    }),
                    _ => self.literal(e),
                }
            }
            _ => self.literal(c),
        }
    }

    fn class(&mut self) -> Node {
        let negated = self.peek() == Some('^');
        if negated {
            self.at += 1;
        }
        let mut ranges = Vec::new();
        loop {
            let c = self.peek().expect("unclosed class");
            self.at += 1;
            if c == ']' {
                break;
            }
            let lo = if c == '\\' {
                let e = self.peek().expect("escape");
                self.at += 1;
                if e == 's' {
                    ranges.extend(SPACE);
                    continue;
                }
                e
            } else {
                c
            };
            if self.peek() == Some('-') && self.p.get(self.at + 1).is_some_and(|&n| n != ']') {
                self.at += 1;
                let hi = self.peek().unwrap();
                self.at += 1;
                ranges.push((lo, hi));
            } else {
                ranges.push((lo, lo));
            }
        }
        Node::Set(Set {
            negated,
            fold: self.fold,
            ranges,
        })
    }
}

fn emit(prog: &mut Vec<Inst>, n: &Node) {
    match n {
        Node::Set(s) => prog.push(Inst::Char(s.clone())),
        Node::Boundary => prog.push(Inst::Boundary),
        Node::Cat(parts) => parts.iter().for_each(|p| emit(prog, p)),
        Node::Alt(arms) => {
            let mut jumps = Vec::new();
            for (i, arm) in arms.iter().enumerate() {
                if i + 1 < arms.len() {
                    let split = prog.len();
                    prog.push(Inst::Split(split + 1, 0));
                    emit(prog, arm);
                    jumps.push(prog.len());
                    prog.push(Inst::Jmp(0));
                    let next = prog.len();
                    prog[split] = Inst::Split(split + 1, next);
                } else {
                    emit(prog, arm);
                }
            }
            let end = prog.len();
            for j in jumps {
                prog[j] = Inst::Jmp(end);
            }
        }
        Node::Rep(sub, min, max) => {
            for _ in 0..*min {
                emit(prog, sub);
            }
            match max {
                None => {
                    let split = prog.len();
                    prog.push(Inst::Split(split + 1, 0));
                    emit(prog, sub);
                    prog.push(Inst::Jmp(split));
                    let end = prog.len();
                    prog[split] = Inst::Split(split + 1, end);
                }
                Some(max) => {
                    let mut splits = Vec::new();
                    for _ in *min..*max {
                        splits.push(prog.len());
                        prog.push(Inst::Split(0, 0));
                        emit(prog, sub);
                    }
                    let end = prog.len();
                    for s in splits {
                        prog[s] = Inst::Split(s + 1, end);
                    }
                }
            }
        }
    }
}

fn word(c: char) -> bool {
    c.is_ascii_alphanumeric() || c == '_'
}

impl Regex {
    pub(crate) fn new(pattern: &str) -> Regex {
        let chars: Vec<char> = pattern.chars().collect();
        let (fold, at) = if pattern.starts_with("(?i)") {
            (true, 4)
        } else {
            (false, 0)
        };
        let mut parser = Parser {
            p: &chars,
            at,
            fold,
        };
        let tree = parser.alt();
        assert_eq!(parser.at, chars.len(), "trailing pattern");
        let mut prog = Vec::new();
        emit(&mut prog, &tree);
        prog.push(Inst::Match);
        Regex { prog }
    }

    fn follow(
        &self,
        list: &mut Vec<(usize, usize)>,
        seen: &mut [usize],
        text: &[char],
        at: usize,
        pc: usize,
        start: usize,
    ) {
        let mut stack = vec![pc];
        while let Some(pc) = stack.pop() {
            if seen[pc] == at {
                continue;
            }
            seen[pc] = at;
            match &self.prog[pc] {
                Inst::Jmp(to) => stack.push(*to),
                Inst::Split(a, b) => {
                    stack.push(*b);
                    stack.push(*a);
                }
                Inst::Boundary => {
                    let before = at > 0 && word(text[at - 1]);
                    let after = at < text.len() && word(text[at]);
                    if before != after {
                        stack.push(pc + 1);
                    }
                }
                _ => list.push((pc, start)),
            }
        }
    }

    /// The first match at or after `from`, as character positions.
    pub(crate) fn find(&self, text: &[char], from: usize) -> Option<(usize, usize)> {
        let mut seen = vec![usize::MAX; self.prog.len()];
        let mut now: Vec<(usize, usize)> = Vec::new();
        let mut next: Vec<(usize, usize)> = Vec::new();
        let mut found = None;
        for at in from..=text.len() {
            if found.is_none() {
                self.follow(&mut now, &mut seen, text, at, 0, at);
            }
            if now.is_empty() && found.is_some() {
                break;
            }
            for &(pc, start) in &now {
                match &self.prog[pc] {
                    Inst::Char(set) => {
                        if at < text.len() && set.hit(text[at]) {
                            self.follow(&mut next, &mut seen, text, at + 1, pc + 1, start);
                        }
                    }
                    Inst::Match => {
                        found = Some((start, at));
                        break;
                    }
                    _ => {}
                }
            }
            now.clear();
            std::mem::swap(&mut now, &mut next);
        }
        found
    }

    pub(crate) fn is_match(&self, text: &[char]) -> bool {
        self.find(text, 0).is_some()
    }

    /// Replaces each match with what `with` makes of it, or keeps it if `None`.
    pub(crate) fn replace_all(
        &self,
        text: &[char],
        mut with: impl FnMut(&[char]) -> Option<Vec<char>>,
    ) -> Vec<char> {
        let mut out = Vec::new();
        let mut done = 0;
        while done <= text.len() {
            let Some((s, e)) = self.find(text, done) else {
                break;
            };
            out.extend_from_slice(&text[done..s]);
            match with(&text[s..e]) {
                Some(r) => out.extend(r),
                None => out.extend_from_slice(&text[s..e]),
            }
            if e == s {
                if let Some(&c) = text.get(e) {
                    out.push(c);
                }
                done = e + 1;
            } else {
                done = e;
            }
        }
        if done < text.len() {
            out.extend_from_slice(&text[done..]);
        }
        out
    }
}
