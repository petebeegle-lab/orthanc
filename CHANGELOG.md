# Changelog

## [0.2.0](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.1.2...orthanc-v0.2.0) (2026-12-20)


### Features

* configure the run limit and back-off in the chart ([6bf7895](https://github.com/petebeegle-lab/orthanc/commit/6bf789578fe88b8c761f05064bd4bdb0f9fe3022))
* let a finished Job carry a retry-at hold ([faa8eff](https://github.com/petebeegle-lab/orthanc/commit/faa8eff1e43e87fd84bd042fc27d3f9bd6bb47e3))
* limit concurrent runs, queue the rest and hold on the usage limit ([482e489](https://github.com/petebeegle-lab/orthanc/commit/482e489bafe9d2dd7d31c7d4501a185c67ae88cc))
* record a Claude usage limit as a held outcome ([f52eaed](https://github.com/petebeegle-lab/orthanc/commit/f52eaeda4eebaab00d35d06bd6ef5c4e570c15d5))
* retry a failed run once, then block the card ([12be2a9](https://github.com/petebeegle-lab/orthanc/commit/12be2a94a565f3e7fc51807ab5957a49b94dced3))


### Bug Fixes

* label the plan comment without a heading ([f927a43](https://github.com/petebeegle-lab/orthanc/commit/f927a43e5a3ad8da4edd252feb08363aeb5905bd))


### Performance Improvements

* build agent image tools in their own cacheable stage ([481b3c0](https://github.com/petebeegle-lab/orthanc/commit/481b3c05c0b6d7fa14f3ad8d8ca7039aecbe5ebc))

## [0.1.2](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.1.1...orthanc-v0.1.2) (2026-12-20)


### Bug Fixes

* release a new agent Job with a patch, not an update ([11e4cee](https://github.com/petebeegle-lab/orthanc/commit/11e4cee5d74d1e5a1bedcb29fb9f64cd6009524b))
* release a new agent Job with a patch, not an update ([ae8d001](https://github.com/petebeegle-lab/orthanc/commit/ae8d001e5ed296ad6792f64602a77bc9555afe7f))

## [0.1.1](https://github.com/petebeegle-lab/orthanc/compare/orthanc-v0.1.0...orthanc-v0.1.1) (2026-12-20)


### Bug Fixes

* link the agent image and the chart to the repository on GHCR ([41ce8bf](https://github.com/petebeegle-lab/orthanc/commit/41ce8bfe90ab6735a031b079cdbdca84aa9473f6))
* link the agent image and the chart to the repository on GHCR ([57eff7f](https://github.com/petebeegle-lab/orthanc/commit/57eff7fa434f62b069ef33d5e5def7d43145be74))
* make Secret files readable by non-root pods, and accept flattened App keys ([f6a0f78](https://github.com/petebeegle-lab/orthanc/commit/f6a0f78a910aa9508ce06e116f13dd7a8b87948c))
* make Secret files readable by non-root pods, and accept flattened App keys ([40f9076](https://github.com/petebeegle-lab/orthanc/commit/40f9076b4ce09b5e683c22f6453228fa91165d6c))
* publish releases without ko's SBOM, and allow re-publishing a tag ([9eb0df5](https://github.com/petebeegle-lab/orthanc/commit/9eb0df5626ac57d06d4c0cefe0607539ba9c5b6a))
* publish releases without ko's SBOM, and allow re-publishing a tag ([3610d7f](https://github.com/petebeegle-lab/orthanc/commit/3610d7fa25e06c4e71e7bce3e63328be740315ce))

## 0.1.0 (2026-12-19)


### Features

* drive the Planning and Building lanes ([3743de4](https://github.com/petebeegle-lab/orthanc/commit/3743de479630835f6230bc571c588b6be18af0de))
* drive the Planning and Building lanes ([4ec5f72](https://github.com/petebeegle-lab/orthanc/commit/4ec5f722afc1e55c0e2f819c4af4af89b0198ec6)), refs [#5](https://github.com/petebeegle-lab/orthanc/issues/5)
* package orthanc as a Helm chart ([13f02e9](https://github.com/petebeegle-lab/orthanc/commit/13f02e903ef0bc6728ffc8125408fda767133810))
* package orthanc as a Helm chart ([5d401cd](https://github.com/petebeegle-lab/orthanc/commit/5d401cdd4b9814128946974e869651b8cec1c426)), refs [#6](https://github.com/petebeegle-lab/orthanc/issues/6)
* read the board as the GitHub App, with the allowlist and orthanc setup ([0712d36](https://github.com/petebeegle-lab/orthanc/commit/0712d368a8af20e9cc57aba61a64e13e004e8cc1))
* read the board as the GitHub App, with the allowlist and orthanc setup ([f6acc80](https://github.com/petebeegle-lab/orthanc/commit/f6acc801231a49307ef5eb44e6243b34e76fcbde)), refs [#3](https://github.com/petebeegle-lab/orthanc/issues/3)
* run an agent as a fenced Kubernetes Job ([f9654c3](https://github.com/petebeegle-lab/orthanc/commit/f9654c3231ce35d7a96a4d71dc3c277b416291d8))
* run an agent as a fenced Kubernetes Job ([0672302](https://github.com/petebeegle-lab/orthanc/commit/0672302dfb1a4840f7201897f6c9f4d540e41111)), refs [#4](https://github.com/petebeegle-lab/orthanc/issues/4)
