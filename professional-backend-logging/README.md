# Installation and validation

Copy the `professional-backend-logging` directory into the skill directory supported by your agent runtime. Keep `SKILL.md` and `references/` together. Runtime-specific registration and activation depend on your host; this package does not assume one. The skill is written in English to preserve technical terminology.

The main file is the sole entry point. References are loaded on demand. `tests/scenarios.md` provides behavioral evaluation cases; it is not an always-loaded instruction module. Package validation checks structure and links only, not agent behavior. Run the scenarios in your actual runtime against disposable repositories before production use.
