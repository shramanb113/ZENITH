# The ZENITH story: what we changed, and what each change cost

Written 2026-12-23, updated 2026-12-24, to be retold. The last section says what is settled and what is not.

## The idea

Most programmers who need search face a bad choice: run a big search server, or pay someone per query. ZENITH's answer is search you import, like a database driver. Three calls and it works.

Everything below is the price of making that sentence true.

## Chapter 1: build everything by hand (February)

The first commit was on 1 February 2026. The next weeks were a tour of how search works, one part at a time: split text into words, cut words to their roots, index them, forgive typos, match words that sound alike, then add "meaning" search using lists of numbers (vectors) that sit close together when two texts mean similar things.

**The trade:** writing it yourself is slow and you repeat solved problems. In return you know where every part can break, which paid off many times later.

## Chapter 2: the hidden second program (February to June)

To turn text into vectors, we ran a small Python program beside the Go one. It worked, but it meant Python, around 600 MB of packages and a setup that could take 20 minutes, for a product that promised "single binary".

So in June the model moved inside the Go program.

**The trade:** we gave up easy access to Python's tools and now need a C compiler to build. We gained one file that just works, and the promise became honest.

## Chapter 3: the bugs that never crashed

The most dangerous bugs raised no error. They just made everything quietly worse.

- **The ranking score that was calculated and thrown away.** We had a good keyword scorer. A leftover threshold meant its result never changed the order. Fixing it took keyword-only recall from 0.41 to 0.59.
- **Indexing that was 40 times slower than it should have been.** Short texts were padded to full length, documents were processed one at a time, and prepared work was thrown away before use.
- **The result limit that did nothing.** Asking for 30 results returned 10.
- **Results that changed between identical runs,** because documents were grouped in random order and the compressed model's output depends on its neighbours.

We also learned that our early headline score rested on only 32 test questions.

**The lesson:** "the tests pass" and "it works well" are different statements. Only measuring tells them apart.

## Chapter 4: throwing our own work away (October)

We had written a whole storage engine by hand. Then we found nothing ever read back what it wrote to disk. We replaced it with Pebble, a proven store from the CockroachDB team, and built an index format designed for how search actually reads.

**The trade:** less to be proud of in the code, far more to trust. Around then the goal also widened, from "a small library you embed" to "a real search database that can also be embedded".

## Chapter 5: built for AI agents (December)

An AI agent does not want ten links. It wants the few passages that answer its question, small enough to fit in its working memory, each with its source. That became `Retrieve`.

The first honest measurements were humbling:

- `Retrieve` scored **lower** than plain search.
- A "reranker", a second model that double-checks the top results and is supposed to improve them, made them **worse** and 100 times slower.
- Long documents were only partly read: the model stopped after 256 pieces of text.

We cut documents into passages, at headings and paragraphs, and measured again. Later the reranker did start to help (on SciFact, about 0.73 to 0.75), though it still costs most of a second per search. We have not proved what flipped it.

**The trade, everywhere in this chapter:** quality against speed against size. Almost nothing is free.

## Chapter 6: the ideas that did not work

We kept a list, because it saves others the trip. Synonym expansion: no measurable gain. Learning from the top results to search again: worse. Smaller passages: no better, twice the index. Boosting code names, grouping results by file: little or nothing.

**The lesson:** an idea that sounds right is a question, not an answer.

## Chapter 7: the needle in the long passage (23 December)

Hide one sentence about expense approvals inside a long document about something else, ask about it in different words, and ZENITH found it **3 times out of 9**.

Why? A passage gets one vector. It is like judging a soup by one spoonful of the whole pot: one unusual ingredient disappears. The single sentence, judged alone, ranked first in 17 of 18 cases.

So we taught `Retrieve` to read sentence by sentence during each search. It found more of the hidden facts. Then came the catches. The first version read hundreds of sentences **while holding a lock**, so one slow search could freeze everyone else. With a model served by Ollama a search took about 40 seconds on a busy laptop. And the repaired version made code search clearly worse.

So we moved the work to indexing time: each passage also stores one vector per group of sentences (`SENTENCE_VECTORS.md`). That found nearly all the hidden facts, with no clear loss on the three test sets. The numbers are in `EVAL.md`.

**The trade:** a slower, larger index, and a search that still takes hundreds of milliseconds to seconds.

## Where it stands

The model we ship is small, and that limits it. So the primary setup is now your own model, served by Ollama (`nomic-embed-text`), with the built-in one as the fallback. Our job is the part around the model: how text is cut, ranked, filtered and handed over. That has to be excellent whichever model sits in the middle.

Settled:

- Sentence-group vectors are on by default; reordering by single sentences (`SentenceRank`) is off.
- `Retrieve` keeps one passage per document and judges passages against the best one found.
- Document grouping, min-max fusion, the identifier boost, the reranker and the new models are in the code but off.

Not settled, or a known limit:

- Search with `Retrieve` is slow. A faster variant was not merged because it missed too many long facts on Ollama.
- `nomic-embed-text` is not better at everything: on the code set it scores lower than the built-in model.
- The confirmation run on the test splits has not been made, and no speed figure from a quiet machine exists.
- An older release that replays a new write-ahead log after a crash loses attributes. Indexes built before this need re-indexing to get sentence groups.

## What you can fairly tell people

| You can say | Be careful about |
|---|---|
| It is one Go program or library, with search by keyword and by meaning, and no separate server needed | Building with meaning search needs a C compiler |
| We measure changes on public test sets and publish what failed | The sets measure search quality, not whether an agent does its job better |
| It is built to hand agents short, sourced passages | Long-fact results are from small planted sets; see `EVAL.md` |
| You can bring your own embedding model | Ollama support and sentence groups are not yet released |

## Five lines to remember

1. Make the promise true before making it bigger.
2. The worst bugs do not crash.
3. Delete what you cannot trust, even if you wrote it.
4. Every gain has a price; say the price out loud.
5. Measure it, then believe it.
