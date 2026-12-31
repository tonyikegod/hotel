# Questions by people: how to judge hotel search (T233)

The program that wrote search can't say how good it is. People who don't work
on it write how they would ask, and what the right answer is, **before**
anybody asks search. Then every question is asked once.

## Who

At least two people. Neither writes more than 60 in 100 of the questions. Best
is four or five from different parts of the country, some who seldom use the
web. Nobody who works on search.

## How many

At least **300**, about at least 12 states. If all 300 are right, we can say
"at least 99 in 100". One wrong needs 473 questions, two need 628, three 773.
So write 500.

## The file

A spreadsheet saved as CSV, with these columns. Give **one** right answer in
each line.

| Column | What to write |
|---|---|
| `question` | just what you would type, slips and all |
| `writer` | your name or initials |
| `hotel` | the hotel's number, from its address on ghms.ng (`/directory/hotel/`**1234**`/…`). Several, when any of them is right: `1234 5678` |
| `place` | or the place, as State/Town: `Lagos/Ikeja`. Every hotel shown must be there |
| `has` | with a place, what it must have: `wifi pool parking restaurant bar gym ac power events` |
| `expect` | or `ask` (the site should ask which place is meant), or `nothing` (we have no such hotel or place) |

```
question,writer,hotel,place,has,expect
that hotel by Allen roundabout with the fountain,Ada,1234,,,
hotel for Uyo wey get light,Tunde,,Akwa Ibom/Uyo,power,
hotels in Idah,Ada,,,,ask
hotels in Accra,Tunde,,,,nothing
```

A good mix, for 500: 150 hotels by name (as you remember it, not copied), 100
hotels by what you know of them, 150 places (big towns, small towns, parts of
towns, spelt your way), 50 with something the hotel must have, 50 that are
unclear or that we can't have. In English, Pidgin, or how you talk.

**Don't try them on ghms.ng first**, and don't show them to anyone who works on
search.

## Ask them

On the server. It only reads:

```bash
sudo -u hms hms search people -data /var/lib/hms -file people.csv
```

It prints each kind of question with its count, never one mixed score, and
says plainly whether the file shows 99% or why it doesn't. It refuses a file
with a mistake in it and names the line. The code after "File" changes when any
letter of the file does: write it down with the result.

`-misses` lists what went wrong. From then on the file is for putting search
right. To judge search again, people write new questions.
