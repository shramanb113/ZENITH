import importlib.util
import unittest
from unittest.mock import patch


@unittest.skipUnless(importlib.util.find_spec("langchain_core"), "requires the langchain extra")
class LangChainRetriever(unittest.TestCase):
    @patch("zenith.search")
    def test_invoke_returns_cited_documents_in_search_order(self, search):
        from langchain_core.documents import Document
        from zenith.langchain import ZenithRetriever

        search.return_value = {"sources": [
            {"text": "Refunds take five days.", "file": "refunds.md", "start_line": 8, "end_line": 9},
            {"text": "Contact billing.", "file": None, "start_line": None, "end_line": None},
        ]}
        retriever = ZenithRetriever(collection="docs")
        documents = retriever.invoke("how do refunds work?")

        search.assert_called_once_with(collection="docs", query="how do refunds work?")
        self.assertEqual(documents, [
            Document(page_content="Refunds take five days.",
                     metadata={"file": "refunds.md", "start_line": 8, "end_line": 9}),
            Document(page_content="Contact billing."),
        ])

    @patch("zenith.search", return_value={"sources": []})
    def test_no_matching_sources(self, search):
        from zenith.langchain import ZenithRetriever

        self.assertEqual(ZenithRetriever(collection="docs").invoke("refunds"), [])
