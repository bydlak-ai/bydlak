use std::collections::HashMap;

use crate::tokenizer::{tokenize, Token};

/// Evaluates an arithmetic expression with variables, honouring operator
/// precedence and parentheses, by recursive descent.
pub fn evaluate(src: &str, vars: &HashMap<String, f64>) -> Result<f64, String> {
    let tokens = tokenize(src)?;
    let mut p = Parser { tokens: &tokens, pos: 0, vars };
    let v = p.expr()?;
    if p.pos != tokens.len() {
        return Err("trailing input".into());
    }
    Ok(v)
}

struct Parser<'a> {
    tokens: &'a [Token],
    pos: usize,
    vars: &'a HashMap<String, f64>,
}

impl Parser<'_> {
    fn expr(&mut self) -> Result<f64, String> {
        let mut v = self.term()?;
        while let Some(t) = self.tokens.get(self.pos) {
            match t {
                Token::Plus => { self.pos += 1; v += self.term()? }
                Token::Minus => { self.pos += 1; v -= self.term()? }
                _ => break,
            }
        }
        Ok(v)
    }

    fn term(&mut self) -> Result<f64, String> {
        let mut v = self.factor()?;
        while let Some(t) = self.tokens.get(self.pos) {
            match t {
                Token::Star => { self.pos += 1; v *= self.factor()? }
                Token::Slash => { self.pos += 1; v /= self.factor()? }
                _ => break,
            }
        }
        Ok(v)
    }

    fn factor(&mut self) -> Result<f64, String> {
        let t = self.tokens.get(self.pos).ok_or("unexpected end")?.clone();
        self.pos += 1;
        match t {
            Token::Number(n) => Ok(n),
            Token::Ident(name) => self.vars.get(&name).copied().ok_or(format!("unknown variable {name}")),
            Token::Minus => Ok(-self.factor()?),
            Token::LParen => {
                let v = self.expr()?;
                match self.tokens.get(self.pos) {
                    Some(Token::RParen) => { self.pos += 1; Ok(v) }
                    _ => Err("missing )".into()),
                }
            }
            other => Err(format!("unexpected {other:?}")),
        }
    }
}
