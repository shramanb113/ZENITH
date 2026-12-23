def evict_oldest_entry(cache):
    """Drop the least recently used cache entry."""
    cache.popitem(last=False)
