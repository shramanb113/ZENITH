import unittest

from check_pr_body import problems

TEMPLATE = """## What and why

<!-- say what -->

## How you checked it

<!-- commands -->

- [ ] A test
- [ ] Format changes: migration
"""


def body(what="Fixes search.", how="go test ./... passed.", a="- [x] A test", b="- [ ] Format changes: migration n/a: no format change"):
    return f"## What and why\n\n{what}\n\n## How you checked it\n\n{how}\n\n{a}\n{b}\n"


class CheckPRBody(unittest.TestCase):
    def test_filled_in_passes(self):
        self.assertEqual(problems(body(), TEMPLATE), [])

    def test_windows_line_endings_pass(self):
        self.assertEqual(problems(body().replace("\n", "\r\n"), TEMPLATE), [])

    def test_empty_description_fails(self):
        self.assertTrue(problems("", TEMPLATE))

    def test_untouched_template_fails(self):
        self.assertEqual(len(problems(TEMPLATE, TEMPLATE)), 4)

    def test_comment_only_section_fails(self):
        self.assertEqual(len(problems(body(what="<!-- later -->"), TEMPLATE)), 1)

    def test_missing_heading_fails(self):
        self.assertTrue(problems(body().replace("## What and why", ""), TEMPLATE))

    def test_checklist_is_not_an_answer(self):
        self.assertEqual(len(problems(body(how=""), TEMPLATE)), 1)

    def test_deleted_item_fails(self):
        self.assertEqual(len(problems(body(a=""), TEMPLATE)), 1)

    def test_unticked_item_without_reason_fails(self):
        self.assertEqual(len(problems(body(a="- [ ] A test"), TEMPLATE)), 1)

    def test_bare_na_fails(self):
        self.assertEqual(len(problems(body(a="- [ ] A test n/a"), TEMPLATE)), 1)

    def test_subheading_is_not_an_answer(self):
        self.assertEqual(len(problems(body(how="### Commands"), TEMPLATE)), 1)

    def test_text_under_a_subheading_counts(self):
        self.assertEqual(problems(body(how="### Commands\n\ngo test ./... passed."), TEMPLATE), [])

    def test_checklist_inside_a_code_block_is_an_example(self):
        self.assertEqual(problems(body(what="```md\n- [ ] A test\n```"), TEMPLATE), [])

    def test_commands_in_a_code_block_are_an_answer(self):
        self.assertEqual(problems(body(how="```sh\n# run\ngo test ./...\n```"), TEMPLATE), [])

    def test_reason_placeholder_is_not_a_reason(self):
        self.assertEqual(len(problems(body(a="- [ ] A test n/a: <reason>"), TEMPLATE)), 1)


if __name__ == "__main__":
    unittest.main()
