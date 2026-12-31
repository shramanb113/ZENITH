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

    @patch("zenith.search")
    def test_pdf_citation_uses_the_matching_page(self, search):
        from zenith.langchain import ZenithRetriever

        search.return_value = {"sources": [{
            "text": "Refunds take five days.", "id": "policy.pdf#p4#c1", "file": "policy.pdf",
            "page": 4, "start_line": None, "end_line": None, "relevance": 0.9,
            "metadata": {"title": "Refund policy", "page": 1, "start_line": 12, "end_line": 18},
        }]}
        document, = ZenithRetriever(collection="docs").invoke("refunds")
        self.assertEqual(document.metadata, {
            "title": "Refund policy", "id": "policy.pdf#p4#c1", "file": "policy.pdf",
            "page": 4, "relevance": 0.9,
        })

    @patch("zenith.search")
    def test_indexed_document_keeps_its_id_and_custom_metadata(self, search):
        from zenith.langchain import ZenithRetriever

        search.return_value = {"sources": [{
            "text": "Contact billing.", "id": "billing-faq", "relevance": 0.8,
            "file": None, "start_line": None, "end_line": None, "page": None,
            "metadata": {"source": "Support handbook", "section": "Billing"},
        }]}
        document, = ZenithRetriever(collection="docs").invoke("billing")
        self.assertEqual(document.metadata, {
            "id": "billing-faq", "source": "Support handbook", "section": "Billing", "relevance": 0.8,
        })

    @patch("zenith.search")
    def test_indexed_document_keeps_its_own_file_and_page(self, search):
        from zenith.langchain import ZenithRetriever

        search.return_value = {"sources": [{
            "id": "a", "text": "Contact billing.", "file": None, "page": None,
            "metadata": {"file": "handbook.txt", "page": 3},
        }]}
        document, = ZenithRetriever(collection="docs").invoke("billing")
        self.assertEqual(document.metadata, {"id": "a", "file": "handbook.txt", "page": 3})

    @patch("zenith.search", return_value={"sources": []})
    def test_no_matching_sources(self, search):
        from zenith.langchain import ZenithRetriever

        self.assertEqual(ZenithRetriever(collection="docs").invoke("refunds"), [])
