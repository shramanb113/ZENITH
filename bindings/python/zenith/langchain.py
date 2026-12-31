"""LangChain retriever for an indexed ZENITH collection."""

from langchain_core.callbacks import CallbackManagerForRetrieverRun
from langchain_core.documents import Document
from langchain_core.retrievers import BaseRetriever

import zenith


class ZenithRetriever(BaseRetriever):
    """Return each matching passage with its source metadata and citation details."""

    collection: str

    def _get_relevant_documents(
        self, query: str, *, run_manager: CallbackManagerForRetrieverRun
    ) -> list[Document]:
        evidence = zenith.search(collection=self.collection, query=query)
        return [
            Document(
                page_content=source["text"],
                metadata={
                    **(source.get("metadata") or {}),
                    **{
                        key: source[key]
                        for key in ("id", "file", "start_line", "end_line", "page", "relevance")
                        if source.get(key) is not None
                    },
                },
            )
            for source in evidence["sources"]
        ]
