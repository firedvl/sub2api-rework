"""The dependency audit check must fail when the audit itself did not run."""
import contextlib
import io
import json
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

import check_pnpm_audit_exceptions as checker


ADVISORY = {'module_name': 'example-package', 'severity': 'high', 'title': 'Example advisory',
            'github_advisory_id': 'GHSA-aaaa-bbbb-cccc'}
EXCEPTION = '''version: 1
exceptions:
  - package: example-package
    advisory: "GHSA-aaaa-bbbb-cccc"
    severity: high
    mitigation: "Example mitigation"
    expires_on: "{expires_on}"
'''


class AuditExceptionTests(unittest.TestCase):
    def check(self, report, exceptions='version: 1\nexceptions:\n'):
        with tempfile.TemporaryDirectory() as directory:
            audit = Path(directory) / 'audit.json'
            audit.write_text(report if isinstance(report, str) else json.dumps(report), encoding='utf-8')
            listed = Path(directory) / 'exceptions.yml'
            listed.write_text(exceptions, encoding='utf-8')
            output = io.StringIO()
            arguments = ['check', '--audit', str(audit), '--exceptions', str(listed)]
            with patch.object(sys, 'argv', arguments), contextlib.redirect_stdout(output), \
                    contextlib.redirect_stderr(output):
                return checker.main(), output.getvalue()

    def test_audit_that_did_not_run_fails(self):
        retired = {'error': {'code': 'ERR_PNPM_AUDIT_BAD_RESPONSE', 'message': 'responded with 410'}}
        for report in (retired, {}, {'metadata': {}}, {'advisories': None}, [], None, '', 'not json'):
            with self.subTest(report=report):
                code, output = self.check(report)
                self.assertEqual(code, 1)
                self.assertIn('did not run', output)
        self.assertIn('responded with 410', self.check(retired)[1])

    def test_clean_report_passes(self):
        for report in ({'advisories': {}}, {'vulnerabilities': {}}):
            with self.subTest(report=report):
                self.assertEqual(self.check(report), (0, 'Audit exceptions validated.\n'))

    def test_high_advisory_needs_a_current_exception(self):
        report = {'advisories': {'1': ADVISORY}}
        self.assertEqual(self.check(report)[0], 1)
        self.assertEqual(self.check(report, EXCEPTION.format(expires_on='2000-01-01'))[0], 1)
        self.assertEqual(self.check(report, EXCEPTION.format(expires_on='9999-12-31'))[0], 0)
        moderate = {'advisories': {'1': {**ADVISORY, 'severity': 'moderate'}}}
        self.assertEqual(self.check(moderate)[0], 0)


if __name__ == '__main__':
    unittest.main()
