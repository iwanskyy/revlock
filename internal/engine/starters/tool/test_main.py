import tempfile
import unittest

from main import main, words


class Words(unittest.TestCase):
    def test_counts(self):
        self.assertEqual(words("one two  three\n"), 3)
        self.assertEqual(words(""), 0)

    def test_missing_file(self):
        with tempfile.TemporaryDirectory() as d:
            self.assertEqual(main([d + "/nothing.txt"]), 1)


if __name__ == "__main__":
    unittest.main()
