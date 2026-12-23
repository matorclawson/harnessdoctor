//! The regular expressions the activity line and the screen rules need, matched
//! the way Go's `regexp` does (leftmost-first, in time linear in the text) and
//! with no outside crate. It reads the subset those patterns use: literals, `.`,
//! classes, `^ $ \b`, `\s \S \d \p{Zs} \t \n \r \f`, groups, `|`, `? * +` and
//! `{n} {n,} {n,m}`, each greedy or lazy, and leading `(?ims)` flags. Anything
//! else is an error, never read as something it does not say: so is folding the
//! case of anything but ASCII, and a pattern too deep or too large.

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
    Assert(Assert),
    Cat(Vec<Node>),
    Alt(Vec<Node>),
    /// The last field is true for a greedy repeat.
    Rep(Box<Node>, u32, Option<u32>, bool),
}

#[derive(Clone, Debug)]
enum Inst {
    Char(Set),
    Assert(Assert),
    Split(usize, usize),
    Jmp(usize),
    Match,
}

#[derive(Clone, Copy, Debug)]
enum Assert {
    Boundary,
    /// `^` and `$`: of the text, or of any line under the `m` flag.
    Start(bool),
    End(bool),
}

pub(crate) struct Regex {
    prog: Vec<Inst>,
}

struct Parser<'a> {
    p: &'a [char],
    at: usize,
    fold: bool,
    multiline: bool,
    dot_newline: bool,
    depth: u32,
}

/// Unicode's space separators, `\p{Zs}`.
const SEPARATORS: [(char, char); 7] = [
    (' ', ' '),
    ('\u{a0}', '\u{a0}'),
    ('\u{1680}', '\u{1680}'),
    ('\u{2000}', '\u{200a}'),
    ('\u{202f}', '\u{202f}'),
    ('\u{205f}', '\u{205f}'),
    ('\u{3000}', '\u{3000}'),
];

type Parsed<T> = Result<T, String>;

const SPACE: [(char, char); 3] = [('\t', '\n'), ('\x0c', '\r'), (' ', ' ')];

impl Parser<'_> {
    fn peek(&self) -> Option<char> {
        self.p.get(self.at).copied()
    }

    fn next(&mut self) -> Parsed<char> {
        let c = self.peek().ok_or("the pattern ends early")?;
        self.at += 1;
        Ok(c)
    }

    fn eat(&mut self, c: char) -> bool {
        let found = self.peek() == Some(c);
        self.at += usize::from(found);
        found
    }

    fn alt(&mut self) -> Parsed<Node> {
        let mut arms = vec![self.cat()?];
        while self.eat('|') {
            arms.push(self.cat()?);
        }
        Ok(if arms.len() == 1 {
            arms.remove(0)
        } else {
            Node::Alt(arms)
        })
    }

    fn cat(&mut self) -> Parsed<Node> {
        let mut parts = Vec::new();
        while let Some(c) = self.peek() {
            if c == '|' || c == ')' {
                break;
            }
            let atom = self.atom()?;
            parts.push(self.repeat(atom)?);
        }
        Ok(Node::Cat(parts))
    }

    fn number(&mut self) -> Parsed<u32> {
        let mut digits = String::new();
        while let Some(d) = self.peek().filter(char::is_ascii_digit) {
            digits.push(d);
            self.at += 1;
        }
        // Go allows no more than 1000.
        match digits.parse() {
            Ok(n) if n <= 1000 => Ok(n),
            _ => Err("bad repeat count".into()),
        }
    }

    fn repeat(&mut self, atom: Node) -> Parsed<Node> {
        let (min, max) = match self.peek() {
            Some('?') => (0, Some(1)),
            Some('*') => (0, None),
            Some('+') => (1, None),
            Some('{') => {
                self.at += 1;
                let min = self.number()?;
                let max = if !self.eat(',') {
                    Some(min)
                } else if self.peek() == Some('}') {
                    None
                } else {
                    Some(self.number()?)
                };
                if self.peek() != Some('}') || max.is_some_and(|max| max < min) {
                    return Err("bad repeat".into());
                }
                (min, max)
            }
            _ => return Ok(atom),
        };
        self.at += 1;
        let greedy = !self.eat('?');
        if matches!(self.peek(), Some('?' | '*' | '+' | '{')) {
            return Err("a repeat of a repeat".into());
        }
        Ok(Node::Rep(Box::new(atom), min, max, greedy))
    }

    fn set(&self, negated: bool, fold: bool, ranges: &[(char, char)]) -> Node {
        Node::Set(Set {
            negated,
            fold,
            ranges: ranges.to_vec(),
        })
    }

    fn atom(&mut self) -> Parsed<Node> {
        Ok(match self.next()? {
            '(' => {
                if self.eat('?') && !self.eat(':') {
                    return Err("an unsupported group".into());
                }
                self.depth += 1;
                if self.depth > DEPTH {
                    return Err("nested too deeply".into());
                }
                let inner = self.alt()?;
                self.depth -= 1;
                if !self.eat(')') {
                    return Err("an unclosed group".into());
                }
                inner
            }
            '[' => self.class()?,
            '.' if self.dot_newline => self.set(true, false, &[]),
            '.' => self.set(true, false, &[('\n', '\n')]),
            '^' => Node::Assert(Assert::Start(self.multiline)),
            '$' => Node::Assert(Assert::End(self.multiline)),
            c @ ('?' | '*' | '+' | '{') => return Err(format!("nothing before {c}")),
            '\\' => match self.next()? {
                'b' => Node::Assert(Assert::Boundary),
                's' => self.set(false, false, &SPACE),
                'S' => self.set(true, false, &SPACE),
                'd' => self.set(false, false, &[('0', '9')]),
                'p' => {
                    let ranges = self.separators()?;
                    self.set(false, false, ranges)
                }
                e => {
                    let c = escaped(e)?;
                    self.folds(c, c)?;
                    self.set(false, self.fold, &[(c, c)])
                }
            },
            c => {
                self.folds(c, c)?;
                self.set(false, self.fold, &[(c, c)])
            }
        })
    }

    /// Folding is read for ASCII, whose two other forms `Set::hit` knows, and
    /// for a character with no case. Go folds more than that.
    fn folds(&self, lo: char, hi: char) -> Result<(), String> {
        let caseless = |c: char| c.to_lowercase().eq([c]) && c.to_uppercase().eq([c]);
        if !self.fold || hi.is_ascii() || (lo == hi && caseless(lo)) {
            Ok(())
        } else {
            Err("folding the case of more than ASCII".into())
        }
    }

    /// The one category read, `{Zs}`.
    fn separators(&mut self) -> Parsed<&'static [(char, char)]> {
        for c in ['{', 'Z', 's', '}'] {
            if !self.eat(c) {
                return Err("an unsupported category".into());
            }
        }
        Ok(&SEPARATORS)
    }

    fn class(&mut self) -> Parsed<Node> {
        let negated = self.eat('^');
        let mut ranges = Vec::new();
        // A "]" that opens a class is one of it.
        let mut first = true;
        loop {
            let c = self.next()?;
            if c == ']' && !first {
                break;
            }
            first = false;
            if c == '[' && self.peek() == Some(':') {
                return Err("an unsupported named class".into());
            }
            let lo = if c == '\\' {
                match self.next()? {
                    's' => {
                        ranges.extend(SPACE);
                        continue;
                    }
                    'd' => {
                        ranges.push(('0', '9'));
                        continue;
                    }
                    'p' => {
                        ranges.extend(self.separators()?);
                        continue;
                    }
                    e => escaped(e)?,
                }
            } else {
                c
            };
            let mut hi = lo;
            if self.peek() == Some('-') && self.p.get(self.at + 1).is_some_and(|&n| n != ']') {
                self.at += 1;
                hi = match self.next()? {
                    '\\' => escaped(self.next()?)?,
                    c => c,
                };
                if hi < lo {
                    return Err("a range backwards".into());
                }
            }
            self.folds(lo, hi)?;
            ranges.push((lo, hi));
        }
        Ok(Node::Set(Set {
            negated,
            fold: self.fold,
            ranges,
        }))
    }
}

/// Groups within groups.
const DEPTH: u32 = 100;
/// Go's limit on counted repeats within one another, multiplied out.
const REPEATS: u64 = 1000;
/// Instructions of one pattern. Go allows far more; no rule needs it.
const SIZE: u64 = 10_000;

/// The product of the repeat counts on the heaviest path.
fn repeats(n: &Node) -> u64 {
    match n {
        Node::Set(_) | Node::Assert(_) => 1,
        Node::Cat(parts) | Node::Alt(parts) => parts.iter().map(repeats).max().unwrap_or(1),
        Node::Rep(sub, min, max, _) => {
            u64::from(max.unwrap_or(*min).max(1)).saturating_mul(repeats(sub))
        }
    }
}

/// How many instructions `emit` would make, or more.
fn size(n: &Node) -> u64 {
    match n {
        Node::Set(_) | Node::Assert(_) => 1,
        Node::Cat(parts) | Node::Alt(parts) => parts.iter().fold(0, |sum: u64, p| {
            sum.saturating_add(size(p).saturating_add(2))
        }),
        Node::Rep(sub, min, max, _) => {
            let copies = u64::from(max.unwrap_or(min.saturating_add(1)));
            size(sub).saturating_add(2).saturating_mul(copies)
        }
    }
}

/// An escaped character that stands for itself or for a control.
fn escaped(e: char) -> Parsed<char> {
    Ok(match e {
        't' => '\t',
        'n' => '\n',
        'r' => '\r',
        'f' => '\x0c',
        c if c.is_ascii_punctuation() => c,
        c => return Err(format!("unsupported escape \\{c}")),
    })
}

fn emit(prog: &mut Vec<Inst>, n: &Node) {
    match n {
        Node::Set(s) => prog.push(Inst::Char(s.clone())),
        Node::Assert(a) => prog.push(Inst::Assert(*a)),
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
        Node::Rep(sub, min, max, greedy) => {
            // The arm tried first is the one listed first.
            let split = |body: usize, end: usize| {
                if *greedy {
                    Inst::Split(body, end)
                } else {
                    Inst::Split(end, body)
                }
            };
            for _ in 0..*min {
                emit(prog, sub);
            }
            match max {
                None => {
                    let at = prog.len();
                    prog.push(Inst::Match);
                    emit(prog, sub);
                    prog.push(Inst::Jmp(at));
                    prog[at] = split(at + 1, prog.len());
                }
                Some(max) => {
                    let mut splits = Vec::new();
                    for _ in *min..*max {
                        splits.push(prog.len());
                        prog.push(Inst::Match);
                        emit(prog, sub);
                    }
                    let end = prog.len();
                    for s in splits {
                        prog[s] = split(s + 1, end);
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
    /// A pattern that is part of the program.
    pub(crate) fn new(pattern: &str) -> Regex {
        Regex::parse(pattern).expect("a built-in pattern")
    }

    /// A pattern from outside, such as a rules file.
    pub(crate) fn parse(pattern: &str) -> Result<Regex, String> {
        let chars: Vec<char> = pattern.chars().collect();
        let mut parser = Parser {
            p: &chars,
            at: 0,
            fold: false,
            multiline: false,
            dot_newline: false,
            depth: 0,
        };
        if pattern.starts_with("(?") && !pattern.starts_with("(?:") {
            parser.at = 2;
            loop {
                match parser.next()? {
                    'i' => parser.fold = true,
                    'm' => parser.multiline = true,
                    's' => parser.dot_newline = true,
                    ')' => break,
                    _ => return Err("unsupported flags".into()),
                }
            }
        }
        let tree = parser.alt()?;
        if parser.at != chars.len() {
            return Err("an unopened group".into());
        }
        if repeats(&tree) > REPEATS || size(&tree) > SIZE {
            return Err("too large a pattern".into());
        }
        let mut prog = Vec::new();
        emit(&mut prog, &tree);
        prog.push(Inst::Match);
        Ok(Regex { prog })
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
                Inst::Assert(kind) => {
                    let holds = match *kind {
                        Assert::Boundary => {
                            let before = at > 0 && word(text[at - 1]);
                            let after = at < text.len() && word(text[at]);
                            before != after
                        }
                        Assert::Start(line) => at == 0 || (line && text[at - 1] == '\n'),
                        Assert::End(line) => at == text.len() || (line && text[at] == '\n'),
                    };
                    if holds {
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
