# redact

Secret detection and redaction before text reaches durable logs.
The caller supplies service secrets; environment and repository dotenv literals are collected here.
Favor redacting too much over leaking a secret. Keep pattern and literal regression tests together.
Never import the app or read its settings from this package.
