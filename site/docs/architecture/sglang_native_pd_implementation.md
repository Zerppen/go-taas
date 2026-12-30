# SGLang Native PD Implementation

## 1. Purpose

This document describes the implementation of SGLang native
Prefill-Decode (PD) serving in Go TaaS.

The implementation covers:

- Native SGLang PD service configuration.
- Prefill and Decode role-specific Engine configuration.
- SGLang Router deployment and configuration.
- KV cache transfer configuration.
- Optional external HiCache L3 backend integration.
- Kubernetes workload reconciliation.
- Configuration validation and unit testing.

The implementation follows one important boundary:

**Go TaaS manages SGLang workloads and their consumer-side configuration.
External KV infrastructure, including Mooncake Master and Store, is
managed independently.**

## 2. Native PD Components

A native PD service consists of three main workload roles:

| Role | Responsibility |
| --- | --- |
| Router | Receives inference requests and routes them to Prefill and Decode |
| Prefill | Processes prompts and generates KV cache |
| Decode | Consumes transferred KV cache and generates output tokens |

The controller reconciles these workloads according to the inference
service configuration.

### 2.1 Router

The SGLang Router is deployed as a standalone workload.

Its responsibilities include:

- Receiving inference requests.
- Discovering Prefill and Decode workers.
- Routing requests to the appropriate workers.
- Coordinating the PD serving workflow.
- Applying configured cache-aware routing behavior when enabled.

The Router is independent of the SGLang Engine process.

The Router image and arguments are configured separately from the
Engine image and Engine arguments.

### 2.2 Prefill Engine

The Prefill Engine processes the input prompt and generates KV cache.

The controller configures the Prefill role through the SGLang
disaggregation settings.

The resulting KV cache is transferred to the Decode Engine through
the selected PD transfer backend.

### 2.3 Decode Engine

The Decode Engine receives KV cache from Prefill and generates
output tokens.

The controller configures the Decode role through the SGLang
disaggregation settings.

Decode-specific arguments must not be applied indiscriminately to
Prefill workers.

## 3. KV Cache Transfer and HiCache

KV cache transfer and HiCache storage are separate features.

### 3.1 PD KV Cache Transfer

PD transfer is responsible for transferring KV cache belonging to
the current request from Prefill to Decode.

The transfer mechanism is selected through SGLang's disaggregation
configuration.

Depending on the selected backend and SGLang version, this may
involve NIXL or Mooncake-related transfer capabilities.

The controller must preserve the existing PD transfer configuration
when adding HiCache integration.

### 3.2 HiCache L3 Storage

HiCache provides an additional KV cache storage layer.

It can be configured to use external backends, including Mooncake
and other supported storage systems.

The HiCache storage configuration is independent of the PD transfer
configuration.

The following settings have different responsibilities:

| Setting | Responsibility |
| --- | --- |
| PD disaggregation arguments | Configure Prefill/Decode behavior |
| PD transfer backend settings | Transfer active-request KV cache |
| `hicache-storage-backend` | Select the HiCache storage backend |
| `hicache-storage-backend-extra-config` | Configure the selected HiCache backend |
| Router `cache-prefix-provider` | Configure Router-side prefix indexing |

The controller must not use HiCache configuration as a replacement
for PD transfer configuration.

## 4. External Mooncake Consumer Integration

### 4.1 Scope

Mooncake is treated as an external dependency.

Go TaaS only configures SGLang HiCache clients to connect to an
existing Mooncake deployment.

The controller must not:

- Create Mooncake Master StatefulSets.
- Create Mooncake Store StatefulSets.
- Create Mooncake Services.
- Scale Mooncake Store replicas.
- Wait for Mooncake workloads to become Ready.
- Create or update Mooncake storage pools.
- Register tenants through Mooncake quota APIs.
- Manage tenant quota lifecycle.
- Delete Mooncake resources when an inference service is deleted.

These responsibilities belong to the external Mooncake operator
or infrastructure deployment.

### 4.2 Configuration

The controller accepts the following configuration:

```yaml
controller:
  mooncake:
    enabled: false
    masterServerAddress: ""
    metadataServer: ""
    protocol: rdma
    deviceName: ""
    enableDecodeHiCache: false