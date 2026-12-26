/*
Copyright 2021. Netris, Inc.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package networkinterface

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/netrisai/netriswebapi/v2/types/port"

	"github.com/hashicorp/terraform-plugin-sdk/helper/schema"
	api "github.com/netrisai/netriswebapi/v2"
	"github.com/netrisai/terraform-provider-netris/netris/exists"
)

func Resource() *schema.Resource {
	return &schema.Resource{
		Description: "Manages Network Interfaces",
		Schema: map[string]*schema.Schema{
			"name": {
				Type:        schema.TypeString,
				Required:    true,
				Description: "Network Interface's exact name",
			},
			"description": {
				Type:        schema.TypeString,
				Optional:    true,
				Description: "Network Interface desired description",
			},
			"nodeid": {
				Type:        schema.TypeInt,
				Required:    true,
				Description: "The node ID to whom this network interface belongs",
			},
			"tenantid": {
				Type:        schema.TypeInt,
				Required:    true,
				Description: "ID of tenant. Users of this tenant will be permitted to manage network interface",
			},
			"initial_tenant_id": {
				Type:        schema.TypeInt,
				Computed:    true,
				Description: "Tenant that owned the network interface before this resource adopted it. Destroy hands it back to this tenant",
			},
			"breakout": {
				Default:      "off",
				ValidateFunc: validateBreakout,
				Type:         schema.TypeString,
				Optional:     true,
				Description:  "Toggle breakout. Possible values: `off`, `disabled`, `manual`, `1x10`, `1x25`, `1x40`, `1x50`, `1x100`, `1x200`, `1x400`, `1x800`, `2x10`, `2x25`, `2x40`, `2x50`, `2x100`, `2x200`, `2x400`, `4x10`, `4x25`, `4x50`, `4x100`, `4x200`, `8x10`, `8x25`, `8x50`, `8x100`. Default value is `off`",
			},
			"mtu": {
				Default:     9000,
				Optional:    true,
				Type:        schema.TypeInt,
				Description: "MTU must be integer between 68 and 9216. Default value is `9000`",
			},
			"autoneg": {
				Default:      "default",
				ValidateFunc: validateAutoneg,
				Type:         schema.TypeString,
				Optional:     true,
				Description:  "Toggle auto negotiation. Possible values: `default`, `on`, `off`. Default value is `default`",
			},
			"speed": {
				Default:      "auto",
				ValidateFunc: validateSpeed,
				Type:         schema.TypeString,
				Optional:     true,
				Description:  "Toggle interface speed, make sure that current node supports the configured speed. Possibe values: `auto`, `1g`, `10g`, `25g`, `40g`, `50g`, `100g`, `200g`, `400g`. Default value is `auto`",
			},
			"fec": {
				Default:      "auto",
				ValidateFunc: validateFec,
				Type:         schema.TypeString,
				Optional:     true,
				Description:  "Forward Error Correction (FEC) mode. Possible values: `auto`, `base-r`, `rs`, `off`. Default value is `auto`. FEC cannot be configured on aggregated (LAG) ports, extension sub-ports, or broken-out ports.",
			},
			"extension": {
				Optional:     true,
				Type:         schema.TypeMap,
				Description:  "Network Interface extension configurations.",
				ValidateFunc: validateExtension,
				Elem: &schema.Resource{
					Schema: map[string]*schema.Schema{
						"extensionname": {
							Type:        schema.TypeString,
							Required:    true,
							Description: "Name for new extension.",
						},
						"vlanrange": {
							ValidateFunc: validatePort,
							Type:         schema.TypeString,
							Required:     true,
							Description:  "VLAN ID range for new extension network interface. Example: `10-15`",
						},
					},
				},
			},
		},
		Create: resourceCreate,
		Read:   resourceRead,
		Update: resourceUpdate,
		Delete: resourceDelete,
		Exists: resourceExists,
		Importer: &schema.ResourceImporter{
			State: resourceImport,
		},
	}
}

func DiffSuppress(k, old, new string, d *schema.ResourceData) bool {
	return true
}

func resourceCreate(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)

	var hwPort *port.Port
	switchID := d.Get("nodeid").(int)
	name := d.Get("name").(string)
	description := d.Get("description").(string)
	breakout := d.Get("breakout").(string)
	tenantID := d.Get("tenantid").(int)

	opts := port.GetPortsOptions{
		SwitchID: switchID,
		PortName: name,
	}

	ports, _, err := clientset.Port().GetByParams(opts)
	if err != nil {
		return err
	}

	for _, p := range ports {
		if portName(p.Port) == name && p.Switch.ID == switchID {
			hwPort = p
			break
		}
	}

	if hwPort == nil {
		return fmt.Errorf("Coudn't find network interface '%s'", name)
	}

	// The pre-adoption owner, so Delete can hand the interface back to it.
	if err := d.Set("initial_tenant_id", hwPort.Tenant.ID); err != nil {
		return err
	}

	portUpdate := portDefault()
	portUpdate.Description = description
	portUpdate.Tenant = port.IDName{ID: tenantID}
	portUpdate.Breakout = breakout
	if breakout == "off" || breakout == "manual" {
		mtu := d.Get("mtu").(int)
		autoneg := d.Get("autoneg").(string)
		if autoneg == "default" {
			autoneg = "none"
		}
		if autoneg == "default" {
			autoneg = "none"
		}
		speed := d.Get("speed").(string)
		fec := d.Get("fec").(string)

		extension := port.PortUpdateExtenstion{}
		ext := d.Get("extension").(map[string]interface{})
		if n, ok := ext["extensionname"]; ok {
			extensionName := n.(string)
			if e, ok := findExtensionByName(extensionName, clientset); ok {
				extension.ID = e.ID
			} else if v, ok := ext["vlanrange"]; ok {
				vlanrange := strings.Split(v.(string), "-")
				from, _ := strconv.Atoi(vlanrange[0])
				to, _ := strconv.Atoi(vlanrange[1])
				extension.VLANFrom = from
				extension.VLANTo = to
				extension.Name = extensionName
			} else {
				return fmt.Errorf("Please provide vlan range for extension \"%s\"", extensionName)
			}
		}

		portUpdate.Mtu = mtu
		portUpdate.AutoNeg = autoneg
		portUpdate.Speed = speedMap[speed]
		portUpdate.Fec = fec
		portUpdate.Extension = extension
	}

	js, _ := json.Marshal(portUpdate)
	log.Println("[DEBUG]", string(js))

	reply, err := clientset.Port().Update(hwPort.ID, portUpdate)
	if err != nil {
		log.Println("[DEBUG]", err)
		return err
	}

	js, _ = json.Marshal(reply)
	log.Println("[DEBUG]", string(js))

	log.Println("[DEBUG]", string(reply.Data))

	if reply.StatusCode != 200 {
		return fmt.Errorf("%s", reply.Data)
	}

	d.SetId(strconv.Itoa(hwPort.ID))
	return nil
}

func resourceRead(d *schema.ResourceData, m interface{}) (err error) {
	defer exists.ReadRecovered("network interface", d.Id(), &err)
	clientset := m.(*api.Clientset)

	id, _ := strconv.Atoi(d.Id())
	hwPort, err := clientset.Port().GetByID(id)
	if err != nil {
		return nil
	}
	if hwPort == nil || hwPort.ID == 0 {
		return exists.NotRead("network interface", d.Id())
	}

	d.SetId(strconv.Itoa(hwPort.ID))
	err = d.Set("name", portName(hwPort.Port))
	if err != nil {
		return err
	}
	err = d.Set("description", hwPort.Description)
	if err != nil {
		return err
	}
	err = d.Set("nodeid", hwPort.Switch.ID)
	if err != nil {
		return err
	}
	err = d.Set("tenantid", hwPort.Tenant.ID)
	if err != nil {
		return err
	}
	err = d.Set("breakout", hwPort.Breakout)
	if err != nil {
		return err
	}
	if hwPort.Breakout == "off" || hwPort.Breakout == "manual" {
		err = d.Set("mtu", hwPort.Mtu)
		if err != nil {
			return err
		}
		autoneg := hwPort.AutoNeg
		if autoneg == "none" {
			autoneg = "default"
		}
		err = d.Set("autoneg", autoneg)
		if err != nil {
			return err
		}
		err = d.Set("speed", speedMapReversed[hwPort.DesiredSpeed])
		if err != nil {
			return err
		}
		err = d.Set("fec", hwPort.Fec)
		if err != nil {
			return err
		}

		var ext *port.PortExtension
		list, err := clientset.Port().GetExtenstion()
		if err != nil {
			return err
		}
		for _, e := range list {
			if e.ID == hwPort.Extension {
				ext = e
			}
		}

		extension := make(map[string]interface{})
		if ext != nil {
			extension["extensionname"] = ext.Name
			extension["vlanrange"] = fmt.Sprintf("%d-%d", ext.VlanFrom, ext.VlanTo)
		}

		err = d.Set("extension", extension)
		if err != nil {
			return err
		}
	}

	return nil
}

func resourceUpdate(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)

	name := d.Get("name").(string)
	description := d.Get("description").(string)
	breakout := d.Get("breakout").(string)
	tenantID := d.Get("tenantid").(int)

	id, _ := strconv.Atoi(d.Id())
	hwPort, err := clientset.Port().GetByID(id)
	if err != nil {
		return nil
	}

	if hwPort == nil {
		return fmt.Errorf("Coudn't find port '%s'", name)
	}

	portUpdate := portDefault()
	portUpdate.Description = description
	portUpdate.Tenant = port.IDName{ID: tenantID}
	portUpdate.Breakout = breakout
	if breakout == "off" || breakout == "manual" {
		mtu := d.Get("mtu").(int)
		autoneg := d.Get("autoneg").(string)
		if autoneg == "default" {
			autoneg = "none"
		}
		speed := d.Get("speed").(string)
		fec := d.Get("fec").(string)

		extension := port.PortUpdateExtenstion{}
		ext := d.Get("extension").(map[string]interface{})
		if n, ok := ext["extensionname"]; ok {
			extensionName := n.(string)
			if e, ok := findExtensionByName(extensionName, clientset); ok {
				extension.ID = e.ID
			} else if v, ok := ext["vlanrange"]; ok {
				vlanrange := strings.Split(v.(string), "-")
				from, _ := strconv.Atoi(vlanrange[0])
				to, _ := strconv.Atoi(vlanrange[1])
				extension.VLANFrom = from
				extension.VLANTo = to
				extension.Name = extensionName
			} else {
				return fmt.Errorf("Please provide vlan range for extension \"%s\"", extensionName)
			}
		}

		portUpdate.Mtu = mtu
		portUpdate.AutoNeg = autoneg
		portUpdate.Speed = speedMap[speed]
		portUpdate.Fec = fec
		portUpdate.Extension = extension
	}

	js, _ := json.Marshal(portUpdate)
	log.Println("[DEBUG]", string(js))

	reply, err := clientset.Port().Update(hwPort.ID, portUpdate)
	if err != nil {
		log.Println("[DEBUG]", err)
		return err
	}

	js, _ = json.Marshal(reply)
	log.Println("[DEBUG]", string(js))

	log.Println("[DEBUG]", string(reply.Data))

	if reply.StatusCode != 200 {
		return fmt.Errorf("%s", reply.Data)
	}

	d.SetId(strconv.Itoa(hwPort.ID))
	return nil
}

func resourceDelete(d *schema.ResourceData, m interface{}) error {
	clientset := m.(*api.Clientset)

	name := d.Get("name").(string)
	tenantID := d.Get("tenantid").(int)
	initialTenantID := d.Get("initial_tenant_id").(int)

	id, _ := strconv.Atoi(d.Id())

	// The controller's free-up clears links and reservations bound to the
	// interface; its settings, a breakout included, stay as they are. It does
	// not change ownership, so the tenant hand-back is a separate edit below.
	reply, err := clientset.Port().FreeUP([]*port.IDName{{ID: id, Name: name}})
	if err != nil {
		log.Println("[DEBUG]", err)
		return err
	}

	js, _ := json.Marshal(reply)
	log.Println("[DEBUG]", string(js))

	log.Println("[DEBUG]", string(reply.Data))

	if reply.StatusCode != 200 {
		return fmt.Errorf("%s", reply.Data)
	}

	if initialTenantID == 0 || initialTenantID == tenantID {
		// No known earlier owner (imported without one), or the interface
		// never changed hands: it stays where it is.
		d.SetId("")
		return nil
	}

	// Only the tenant changes: the interface keeps its breakout and settings.
	hwPort, err := clientset.Port().GetByID(id)
	if err != nil {
		log.Println("[DEBUG]", err)
		return err
	}
	if hwPort == nil {
		return fmt.Errorf("network interface '%s' (%d) not found for tenant hand-back", name, id)
	}
	portUpdate := currentSettings(hwPort)
	portUpdate.Tenant = port.IDName{ID: initialTenantID}

	reply, err = clientset.Port().Update(id, portUpdate)
	if err != nil {
		log.Println("[DEBUG]", err)
		return err
	}

	js, _ = json.Marshal(reply)
	log.Println("[DEBUG]", string(js))

	log.Println("[DEBUG]", string(reply.Data))

	if reply.StatusCode != 200 {
		return fmt.Errorf("%s", reply.Data)
	}

	// Verify the hand-back persisted.
	hwPort, err = clientset.Port().GetByID(id)
	if err != nil {
		log.Println("[DEBUG]", err)
		return err
	}
	if hwPort == nil {
		return fmt.Errorf("network interface '%s' (%d) disappeared during tenant hand-back", name, id)
	}
	if hwPort.Tenant.ID != initialTenantID {
		return fmt.Errorf("network interface '%s' (%d) is still owned by tenant %d after hand-back", name, id, hwPort.Tenant.ID)
	}

	d.SetId("")
	return nil
}

// Import ID: "<interface id>" or "<interface id>:<initial tenant id>", the
// latter for an interface adopted from another tenant (e.g. moved over from
// netris_port, whose state carries initial_tenant_id). For a broken-out
// interface the controller does not report mtu/autoneg/speed/fec; they take
// their schema defaults, as a created one has them.
func resourceImport(d *schema.ResourceData, m interface{}) ([]*schema.ResourceData, error) {
	parts := strings.SplitN(d.Id(), ":", 2)
	if _, err := strconv.Atoi(parts[0]); err != nil {
		return nil, fmt.Errorf("import ID must be <interface id>[:<initial tenant id>], got %q", d.Id())
	}
	d.SetId(parts[0])
	if len(parts) == 2 {
		initial, err := strconv.Atoi(parts[1])
		if err != nil {
			return nil, fmt.Errorf("import ID must be <interface id>[:<initial tenant id>], got %q", d.Id())
		}
		if err := d.Set("initial_tenant_id", initial); err != nil {
			return nil, err
		}
	}
	// Read swallows a lookup error (an existing resource keeps its state);
	// an import must not take an interface that is not there.
	id, _ := strconv.Atoi(parts[0])
	if hwPort, err := m.(*api.Clientset).Port().GetByID(id); err != nil || hwPort == nil {
		return nil, fmt.Errorf("network interface %s not found: %v", parts[0], err)
	}
	if err := resourceRead(d, m); err != nil {
		return nil, err
	}
	breakout := d.Get("breakout").(string)
	if breakout != "off" && breakout != "manual" {
		for k, v := range map[string]interface{}{"mtu": 9000, "autoneg": "default", "speed": "auto", "fec": "auto"} {
			if err := d.Set(k, v); err != nil {
				return nil, err
			}
		}
	}
	return []*schema.ResourceData{d}, nil
}

func resourceExists(d *schema.ResourceData, m interface{}) (ok bool, err error) {
	defer exists.Recovered("network interface", d.Id(), &ok, &err)
	clientset := m.(*api.Clientset)
	id, _ := strconv.Atoi(d.Id())
	port, err := clientset.Port().GetByID(id)
	if err != nil {
		return exists.Settle("network interface", id, err, exists.Ports(clientset))
	}

	if port == nil || port.ID == 0 {
		return exists.Settle("network interface", id, nil, exists.Ports(clientset))
	}

	return true, nil
}
