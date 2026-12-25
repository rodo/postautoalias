# Changelog

## [1.4.0](https://github.com/rodo/postautoalias/compare/v1.3.2...v1.4.0) (2026-12-25)


### Features

* add a 'list' command mailing the sender's aliases with their creation date ([#48](https://github.com/rodo/postautoalias/issues/48)) ([35a01a8](https://github.com/rodo/postautoalias/commit/35a01a82cb8dcc065f44fc90e9ade0986de4676a))

## [1.3.2](https://github.com/rodo/postautoalias/compare/v1.3.1...v1.3.2) (2026-12-24)


### Security

* bound audit_log growth from unauthenticated attempts (CWE-770) ([#44](https://github.com/rodo/postautoalias/issues/44)) ([5f963aa](https://github.com/rodo/postautoalias/commit/5f963aa853dda607e41a78c98f0db9fc89980896))
* bound audit_log growth from unauthenticated attempts (CWE-770) ([#44](https://github.com/rodo/postautoalias/issues/44)) ([01a8ce6](https://github.com/rodo/postautoalias/commit/01a8ce62962de3e467cd6e09cc5a48339bf32d50))


### Documentation

* add the package URL (purl) to the README ([#45](https://github.com/rodo/postautoalias/issues/45)) ([d4072ed](https://github.com/rodo/postautoalias/commit/d4072edbf5bcc1f9898a6d7eb6f186f78311506b))
* bilingual contributing guide (EN + FR) ([#46](https://github.com/rodo/postautoalias/issues/46)) ([f6e115e](https://github.com/rodo/postautoalias/commit/f6e115e2106a2c04cf6f54f4d050141e70b6d3e8))

## [1.3.1](https://github.com/rodo/postautoalias/compare/v1.3.0...v1.3.1) (2026-12-23)


### Security

* restrict alias creation to the SASL identity's own domain (CWE-863) ([#41](https://github.com/rodo/postautoalias/issues/41)) ([fc47ae7](https://github.com/rodo/postautoalias/commit/fc47ae7b70ac887cbbc2bed58cf72427f8b04f07))

## [1.3.0](https://github.com/rodo/postautoalias/compare/v1.2.2...v1.3.0) (2026-12-23)


### Features

* add --check and --config options ([#35](https://github.com/rodo/postautoalias/issues/35)) ([2c1c09a](https://github.com/rodo/postautoalias/commit/2c1c09a79bf52fff469a8a54550f2428bf9dfcea))
* add --verbose option tracing every step on stderr ([#40](https://github.com/rodo/postautoalias/issues/40)) ([a3bf2e2](https://github.com/rodo/postautoalias/commit/a3bf2e27314a976662504bcbc44e4111a667ae6c))
* readable aliases from the SASL login and a French word list ([#39](https://github.com/rodo/postautoalias/issues/39)) ([6440a81](https://github.com/rodo/postautoalias/commit/6440a8156889711c46e31c96d961814c99a13d8d))


### Documentation

* add a sample message.eml and a manual test without Postfix ([#37](https://github.com/rodo/postautoalias/issues/37)) ([b1164d3](https://github.com/rodo/postautoalias/commit/b1164d3428d56761340405fde204df09da58369a))
* ship examples/message.eml as a ready-to-use test message ([#38](https://github.com/rodo/postautoalias/issues/38)) ([b17194c](https://github.com/rodo/postautoalias/commit/b17194ca947aa9046b8fbfb5820128adc308d0df))

## [1.2.2](https://github.com/rodo/postautoalias/compare/v1.2.1...v1.2.2) (2026-12-19)


### Documentation

* add a security policy ([#27](https://github.com/rodo/postautoalias/issues/27)) ([9b9063a](https://github.com/rodo/postautoalias/commit/9b9063ac2b6febd2e4b5286c6e5f18f525269e58))

## [1.2.1](https://github.com/rodo/postautoalias/compare/v1.2.0...v1.2.1) (2026-12-19)


### Security

* reject control bytes in SASL identity and terminate sendmail options ([696ee88](https://github.com/rodo/postautoalias/commit/696ee884389cdf7d5d1e0d06660b677d6f66ba12))
* sanitize non-UTF-8 header values and bound destroy target length ([7d682a8](https://github.com/rodo/postautoalias/commit/7d682a8af28199c1c028dce466dabd73b73cfc13))


### Documentation

* document require_sasl restriction-class variant for the trigger ([b24cd42](https://github.com/rodo/postautoalias/commit/b24cd42d306627ff045fd97a6b3fbf9c37fa0796))
* translate README and INSTALLATION to English ([69d88dd](https://github.com/rodo/postautoalias/commit/69d88dd35b5cab89905ee5bf3297cd2344abc087))
