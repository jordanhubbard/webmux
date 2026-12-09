# Parallel native screen fixture outputs

[#857](https://github.com/jordanhubbard/webmux/issues/857) preserves the original Windows ARM64 failure: a worker reads a capture file while another worker truncates the same output path during setup. The maintained regression executes the actual setup prefix and forces that overlap using real files. It fails before the path repair and passes with distinct worker capture and log files.

The [receipt](receipt.json) binds the original native artifact, repair file hashes and complete strict/helper results to the retained raw compressed logs. The original 1384 comparisons, two fully parallel workers, native case inventory, assertions and budgets remain required. Current-head native qualification and all other required PR checks are pending. This fixture repair grants no broader native, authority, recovery or release acceptance.
