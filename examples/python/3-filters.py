"""Metadata filters: equals, any of, ranges, none of, and document removal.

    pip install zenith-search
    python 3-filters.py
"""
import zenith

zenith.index(
    collection="tickets",
    documents=[
        {
            "id": "INC-1",
            "text": "Login fails with an expired token.",
            "metadata": {"service": "auth", "year": 2026},
        },
        {
            "id": "INC-2",
            "text": "Expired card tokens are charged twice.",
            "metadata": {"service": "billing", "year": 2025},
        },
        {
            "id": "INC-3",
            "text": "Token cache is not cleared on logout.",
            "metadata": {"service": "auth", "year": 2024},
        },
    ],
)


def ids(filters):
    res = zenith.search(
        collection="tickets",
        query="expired token",
        filters=filters,
        min_relevance=-1,
    )
    return [s["id"] for s in res["sources"]]


print("auth only      ", ids({"service": "auth"}))
print("auth or billing", ids({"service": ["auth", "billing"]}))
print("2025 and later ", ids({"year": {"gte": 2025}}))
print("not billing    ", ids({"service": {"not": "billing"}}))

zenith.remove(collection="tickets", id="INC-3")
print("after removal  ", ids({"service": "auth"}))

zenith.close()
