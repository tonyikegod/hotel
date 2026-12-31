# How we judge hotel search

Written on 30 December 2026, **before** search was changed (T187). It says
what is measured, with what, and what the numbers do not say.

## The rule

- 99% is a target to measure against. It is not a claim.
- Each measure below has its own count. They are never added into one score.
- A number always comes with how many questions it is from, and the lowest
  share we can be 95% sure of (exact binomial, one side).
- "I don't know" is a right answer when we don't know. A wrong town, a wrong
  distance or a room that isn't free is worse than an empty list.

## What is measured

| Measure | Question | Right answer | Target |
|---|---|---|---|
| Name and town | "Palm Court Hotel, Ikeja" | that hotel, first | 99% at least (lower bound) |
| Name | a name only one hotel has | that hotel, first | 99% at least |
| Short name | without "Hotel", "Suites"…, with the town | that hotel, first | reported |
| Typo | one slip in the longest word, with the town | that hotel, first | reported |
| Shared name | a name hotels in several towns have | all of them, before any other | reported |
| Place | "hotels in Aba" | every hotel on the page is in that town | 99%; no hotel of another state |
| Facility | "hotels with a pool in Aba" | in the town, and said to have a pool | no hotel without it; nDCG@10 0.90, recall@10 0.95 |
| Free rooms | shown free for these dates | the hotel's own system agrees at that moment | 99%; no hotel out of date shown as free |
| Position | a pin or a distance | a position a person approved | owned by the map work, not by search |
| Answers | a valid search | a page within the time below, never an error | 99.9% over 30 days; not measurable before it is live |

Time, 95 of 100 searches, on the server itself (not the phone's network):
suggestions 50 ms, a name 100 ms, with a place or distance 150 ms, with dates
300 ms.

## With what

`internal/guide/searchcheck.go` makes the questions from a directory and
scores them. It asks as the `/find` page asks.

- **Two halves.** Every hotel and town is in "dev" or "holdout" by a hash of
  its number or name, for good. Search is worked on with dev only. Holdout is
  run at the start and at the end, and its misses are not printed.
- **One question of a kind for each hotel**, so answers are independent.
- **Not search's own idea of a name.** Which hotels share a name is decided by
  the map's code (`geoindex.NameKey`), not by search.

Two directories can be used:

1. **Made up** (in the tests): 8,000 hotels in 96 real towns, with the traps of
   real addresses, such as "Aba Road" in Port Harcourt. Dev and holdout use
   different directories with different made-up names. It proves the code. It
   says nothing about how many real hotels we know.
2. **The real one**, on the server, with the owner's approval. It only reads:

   ```bash
   hms search check -data /var/lib/hms -part holdout
   ```

People's own words can't be made by a program. For those, two people who
don't work on search each write how they would look for hotels they know, in a
CSV with the columns `question` and `hotel` (the number in its address on
ghms.ng), and:

   ```bash
   hms search check -data /var/lib/hms -file people.csv
   ```

At least 299 questions, all right, are needed before anyone may say "99%".
200 are not enough. 1,000 are better, spread over states, small towns,
misspellings and shared names.

For places, facilities and questions that should be asked back, use
`hms search people` instead: [search-people.md](search-people.md).

## The frozen start

Main at `d5e559c`, made-up directories, cgo test driver.
Share of questions right, first (`n`; at least, with 95% certainty):

| Question | Dev | Holdout |
|---|---|---|
| Name and town (1,500) | 99.1% (98.6%) | 99.1% (98.5%) |
| Name (1,500) | 98.3% (97.7%) | 98.4% (97.8%) |
| Short name (1,500) | 96.1% (95.2%) | 96.3% (95.4%) |
| Typo (1,500) | 96.3% (95.4%) | 95.3% (94.3%) |
| Shared name (177 / 158) | 71.2% (65.1%) | 69.6% (63.0%) |
| Place, whole page right (48 / 40) | 77.1% (64.9%), 31 answers in another state | 80.0% (66.8%), 29 answers in another state |
| Facility, whole page right (48 / 40) | 0.0%, 304 answers without the facility | 0.0%, 266 answers without the facility |

Question files: dev `sha256 f7aa819e…a3de8f`, holdout `sha256 b9d0d4bb…2617c7`.
The test prints the full sum, so a changed question shows.

Speed is in `docs/agentC-discovery-completion.md`.

## Written questions (T210)

`internal/guide/made/questions.txt` has 390 questions as people type them, for
every state and Abuja: towns, parts of towns, "Aba Road" traps, slips, Pidgin,
facilities, money, dates, people, "near me", two places at once, hotels whose
names contain such words, and questions with nothing to find. Each says what
must happen. Written and committed **before** search was changed
(`sha256 48535fac…73e853`).

They are asked of the real results page: the address is opened, a redirect is
followed, and what the page shows is judged against the records. One question
counts as right only if everything asked of it is.

- Half (218, by a hash of the question) is for finding faults. The other half
  (172) is only counted; its misses are never printed.
- `made/fresh.txt` is a second set of 60, written after the changes and scored
  once before anything in it was put right.
- **They are not independent people.** The same program wrote the questions and
  the search. They show what search can read, not how often real guests will be
  satisfied. The 300 questions by people are still needed.

```bash
HMS_QUESTIONS=20000 go test -tags devsqlite -run 'TestQuestions$' -v ./internal/cloud
```
