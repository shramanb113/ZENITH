# Glossary

The words ZENITH uses, and what each one means to a person using it.

**Document**
A piece of text you store under an id you choose. Storing a document with an id that already exists replaces it.

**Chunk**
A slice of a larger file (a page region of a PDF, one block of OCR text from an image) stored as its own document so a search can point at the part that matched. A chunk remembers which file, page and position it came from.

**Attribute**
A small labelled value attached to a document (a tenant, a language, a year). Attributes are for narrowing and grouping results, not for being searched as text.

**Filter**
A condition on attributes that decides which documents a search may return.

**Facet**
A count of how many matching documents carry each value of an attribute.

**Index**
Everything ZENITH knows about your documents, kept on disk so searches are fast and survive a restart.

**Collection**
A named, separate index inside one running server. Collections never see each other's documents.

**Namespace**
A temporary collection that lives only in memory and disappears when the server restarts.

**Search**
Finding the documents that best match a query, combining exact words, near-miss spelling, similar sounds and similar meaning into one ranking.

**Semantic search**
The part of search that matches meaning rather than words. It needs an embedding model; without one, ZENITH still searches by words alone and says so.

**Embedding model**
The model that turns text into numbers that capture meaning. An index remembers which model built it and refuses to be opened with a different one.

**Hit**
One document returned by a search, with its score.

**Passage**
The text of a hit as it is shown back to a reader or handed to a language model.

**Context**
A ready-to-use block of the best passages for a question, trimmed to a size budget, with near-duplicates removed and each passage numbered.

**Citation**
The number beside a passage in a context, and the source it points back to.

**Transaction**
A group of document changes that is stored completely or not at all, even if the power fails halfway.

**Checkpoint**
The moment recent changes are folded into the main on-disk index so the recovery log can be emptied.

**Recovery log**
The record of changes made since the last checkpoint. After a crash it is replayed so nothing acknowledged is lost.

**Legacy journal**
The old server's separate record of unsaved changes. A new server drains it into the index once, on its first start, and sets it aside.

**Relevance**
How likely a result truly answers the question, from 0 to 1. A keyword match, a typo or sound-alike match, or a meaning match well above the model's everyday similarity all raise it. Unlike a score, it does not depend on what else was found: a poor list stays poor.

**Score**
How a result ranks against the other results of the same search. The best result of any list scores highest, whether or not it is any good. Use relevance to decide whether to show it.

**Source file**
The file a document or chunk was made from. An index can be checked against the files it was built from.

**Stale document**
A document whose source file no longer exists. Pruning removes it; indexing a folder prunes automatically.

**In sync**
An index is in sync with a folder when it holds exactly the documents of the files currently there, no more and no fewer.

**Skipped file**
A file indexing deliberately left out because it cannot make a useful document. It is reported with the reason, not counted as a failure.

**Not indexable**
The reasons a file is skipped: it is empty, it looks like a binary file, or it is larger than 32 MB.
