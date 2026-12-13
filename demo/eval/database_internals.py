"""A labelled question set for the book "Database Internals" (Alex Petrov, O'Reilly).

Ground truth is the book's own table of contents, not ZENITH's output: a passage is
relevant to a question when its page lies inside the section(s) that treat the topic.
Questions are written the way a reader would ask them, several with typos or without
the book's wording, plus questions the book cannot answer, some of which share words
with it on purpose ("neural network", "log cabin", "Paxos island").
"""

# (question, [section titles that answer it])
POSITIVE = [
    ("how does a B-tree split a node when it is full", ["B-Tree Node Splits", "Propagating Splits and Merges"]),
    ("what happens when two B-tree nodes become too empty", ["B-Tree Node Merges"]),
    ("why are SSDs different from hard drives for databases", ["Hard Disk Drives", "Solid State Drives"]),
    ("what is a write-ahead log used for", ["Recovery", "Log Semantics"]),
    ("steal and force buffer policies", ["Steal and Force Policies"]),
    ("ARIES recovery algorithm", ["ARIES"]),
    ("difference between row and column stores", ["Column- Versus Row-Oriented DBMS"]),
    ("what are the transaction isolation levels", ["Isolation Levels", "Transaction Isolation"]),
    ("optimistic versus pessimistic concurrency control", ["Optimistic Concurrency Control", "Pessimistic Concurrency Control"]),
    ("multiversion concurrency control and snapshots", ["Multiversion Concurrency Control"]),
    ("how do slotted pages store variable-size records", ["Slotted Pages", "Page Structure"]),
    ("checksums to detect corrupted pages", ["Checksumming"]),
    ("copy-on-write B-trees like LMDB", ["Copy-on-Write"]),
    ("lock-free Bw-tree delta chains", ["Bw-Trees"]),
    ("why does an LSM tree need compaction", ["Maintenance in LSM Trees", "LSM Trees"]),
    ("what is a bloom filter used for in a database", ["Bloom Filters"]),
    ("sorted string tables on disk", ["Sorted String Tables"]),
    ("read, write and space amplification tradeoffs", ["Read, Write, and Space Amplification"]),
    ("separating keys from values to cut write amplification", ["WiscKey", "Unordered LSM Storage"]),
    ("how are deleted keys handled in an LSM tree", ["Updates and Deletes"]),
    ("detecting that a node in a cluster has crashed", ["Failure Detection"]),
    ("phi accrual failure detector", ["Phi-Accural Failure Detector"]),
    ("choosing a new leader when the old one dies", ["Leader Election"]),
    ("the bully algorithm", ["Bully Algorithm"]),
    ("what does the CAP theorem say", ["Infamous CAP"]),
    ("linearizability explained", ["Linearizability"]),
    ("eventual consistency and CRDTs", ["Eventual Consistency", "Strong Eventual Consistency and CRDTs"]),
    ("vector clocks for tracking causality", ["Causal Consistency", "Ordering"]),
    ("read repair and hinted handoff", ["Read Repair", "Hinted Handoff"]),
    ("using merkle trees to compare replicas", ["Merkle Trees"]),
    ("gossip protocols for spreading information", ["Gossip Dissemination"]),
    ("what if the coordinator fails in two-phase commit", ["Two-Phase Commit", "Coordinator Failures in 2PC"]),
    ("how does Spanner order transactions across data centers", ["Distributed Transactions with Spanner"]),
    ("consistent hashing for partitioning data", ["Consistent Hashing", "Database Partitioning"]),
    ("how does the Paxos algorithm reach agreement", ["Paxos"]),
    ("how does Raft elect a leader", ["Raft"]),
    ("byzantine fault tolerance", ["Byzantine Consensus"]),
    ("the two generals problem", ["Two Generals"]),
    ("FLP impossibility result", ["FLP Impossibility"]),
    ("how does the page cache decide what to evict", ["Cache Eviction", "Page Replacement"]),
    ("how are variable length strings stored in a binary file format", ["Strings and Variable-Size Data", "Binary Encoding"]),
    ("bulk loading a B-tree from sorted data", ["Bulk Loading"]),
    ("fragmentation and vacuum maintenance of pages", ["Vacuum and Maintenance"]),
    ("network partitions and partial failures", ["Network Partitions and Partial Failures"]),
    ("how does an in-memory database stay durable", ["Durability in Memory-Based Stores"]),
    # typos and spelling variants
    ("bloom filtr false postives", ["Bloom Filters"]),
    ("Paxoss consensus algorythm", ["Paxos"]),
    ("serializabilty of transactions", ["Serializability"]),
    ("linearisability", ["Linearizability"]),
    ("mulitversion concurency control", ["Multiversion Concurrency Control"]),
    ("kubernetes style leadr electon", ["Leader Election"]),
    # no word in common with the answer
    ("how do databases survive a power cut", ["Recovery", "Durability in Memory-Based Stores"]),
    ("keeping copies of data on several machines in sync", ["Replication and Consistency", "Anti-Entropy and Dissemination"]),
    ("what stops two people editing the same row at the same time", ["Concurrency Control"]),
]

# Questions the book cannot answer. The second group shares words with it on purpose.
NEGATIVE = [
    "best pasta recipe",
    "who won the football world cup",
    "capital city of Australia",
    "symptoms of the flu",
    "how to change a flat car tire",
    "stock market prediction tips",
    "python list comprehension syntax",
    "how to lose weight quickly",
    "weather forecast for London tomorrow",
    "movie recommendations for the weekend",
    "how to write a cover letter",
    "tax filing deadline this year",
    "how to knit a sweater",
    "how tall is mount everest",
    "best beaches in Thailand",
    # tempting: they share words with the book
    "how to train a neural network",
    "training a deep neural network with gradient descent",
    "convolutional network for image classification",
    "social network friend recommendations",
    "ethernet network cable wiring",
    "learning to play the guitar",
    "how to elect a class president",
    "how to prune an apple tree",
    "river bank erosion",
    "building a log cabin",
    "page layout in Microsoft Word",
    "gossip about celebrities",
    "heartbeat monitor for patients",
    "Paxos island Greek holiday",
    "cloud server pricing comparison",
]

# Hard paraphrases: they share (almost) no words with the passage that answers them.
HARD = [
    ("what happens when the machine loses power in the middle of a write", ["Recovery", "Log Semantics"]),
    ("how do I stop two copies of the same data from disagreeing", ["Replication and Consistency", "Anti-Entropy and Dissemination"]),
    ("how do servers agree on which one is in charge", ["Leader Election", "Consensus"]),
    ("what to do when a machine in the cluster stops answering", ["Failure Detection"]),
    ("storing data in sorted files that get merged later in the background", ["LSM Trees", "Maintenance in LSM Trees"]),
    ("how to avoid hitting the disk when the key is surely absent", ["Bloom Filters"]),
    ("ordering events when the clocks of different machines do not agree", ["Clocks and Time", "Ordering", "Causal Consistency"]),
    ("how to undo a half finished transaction after a crash", ["Recovery", "ARIES", "Log Semantics"]),
    ("keeping the most used pages in memory", ["Buffer Management", "Cache Eviction", "Page Replacement"]),
    ("why writing in big sequential chunks beats small random writes", ["Hard Disk Drives", "Solid State Drives", "LSM Trees"]),
]
