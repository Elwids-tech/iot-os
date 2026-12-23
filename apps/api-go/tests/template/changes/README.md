# Changes to the recorded answers

`../frozen.sql.gz` holds what the PHP application answered to each request the tests
replay. It is never written again. When an answer is meant to change, add an SQL file here
that changes it, in the pull request that changes the application:

```sql
-- 20270115_device_page_size.sql: a page of devices holds 50 rows, not 25.
update api_go_test.examples
set example = jsonb_set(example::jsonb, '{response,body,meta,per_page}', '50')::json
where name = 'devices.index';
```

Files run in the order of their names, after the frozen file and the platform's migrations,
when `tooling/api-go/prepare-test-db` builds the template. A failing replay names its
example; this prints one:

```sh
gunzip -c apps/api-go/tests/template/frozen.sql.gz | grep "^devices.index$(printf '\t')"
```

New behaviour needs no recorded answer: write a test that says what it expects.
