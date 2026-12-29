"""Answer from support documents, and say so when they do not cover the question.

    pip install zenith-search
    python support_docs.py
"""
import zenith

zenith.index(collection="support-example", path="../sample-docs")

for question in ["how long do I have to send something back?",
                 "I forgot my password",
                 "how do I make pizza dough?"]:
    sources = zenith.search(collection="support-example", query=question, top_k=1)["sources"]
    print(f"\nQ: {question}")
    if not sources or sources[0]["relevance"] < 0.5:
        print("   Not in the documents.")
        continue
    best = sources[0]
    print("  ", best["text"].split("\n\n")[-1].strip())
    print(f"   source: {best['file']}:{best['start_line']}-{best['end_line']}")

zenith.close()
