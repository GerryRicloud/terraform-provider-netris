---
page_title: "netris_serverclustertemplate Data Source - terraform-provider-netris"
subcategory: ""
description: |-
  Looks a server cluster template up by name.
---

# Data Source: netris_serverclustertemplate

Finds a server cluster template by name, for a configuration that uses a
template another configuration created. (sanshan fork)

## Example Usage

```hcl
data "netris_serverclustertemplate" "cpu" {
  name = "cpu-a-template-v1"
}
```

## Schema

### Required

- **name** (String) The template's name.

### Read-Only

- **id** (String) The template's ID.
