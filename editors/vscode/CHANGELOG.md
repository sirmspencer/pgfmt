# Changelog

## 0.1.8

- Publishes the 0.1.7 changes. 0.1.7 was not released.

## 0.1.7

- New `singleJoinOn` and `joinParens` settings. By default a join keeps the author's choice: a single `on` condition stays on the join's line or the line below, and parentheses around the whole condition are kept. Several conditions always break onto separate lines: in parentheses, like other parenthesized groups, and without them, below the join.
- Settings are layered: `~/.pgfmt.json` applies to every file, and each `.pgfmt.json` closer to the file overrides only the settings it names.
- A placeholder written directly after a word, as in `g.id:more` or `salesforce_:column`, stays attached to it instead of printing as a `$0001` stand-in.

## 0.1.6

- Placeholders can stand for a parenthesized list, as in `values :rows` and `in :ids`, for set assignments, as in `update t set :assignments`, and for elements of an `array[...]` constructor.
- A placeholder after a dot, as in `t.:column`, is read as a name, so the statement keeps its meaning.
- A placeholder fragment stays between the words it was written between, as in `on conflict :target do nothing`, including at the end of a statement without a semicolon.
- A typed placeholder keeps its form: `interval :age` is no longer rewritten as `:age::interval`.

## 0.1.0

- First release.
