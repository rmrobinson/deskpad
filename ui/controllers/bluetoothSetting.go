package controllers

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/muka/go-bluetooth/bluez/profile/adapter"
	"github.com/muka/go-bluetooth/bluez/profile/agent"
	"github.com/muka/go-bluetooth/bluez/profile/device"
)

const (
	bluetoothRefreshTimeout = time.Second * 5
)

// BluetoothDevice represents a Bluetooth device
type BluetoothDevice struct {
	Address string
	Name    string

	btDevice *device.Device1
}

// Connected returns if this Bluetooth device is connected or not
func (bt *BluetoothDevice) Connected() bool {
	if bt.btDevice == nil {
		return false
	}
	return bt.btDevice.Properties.Connected
}

// BluetoothSetting is a controller to interface with the Bluetooth subsystem.
type BluetoothSetting struct {
	adapter   *adapter.Adapter1
	adapterID string

	devices []BluetoothDevice
}

// NewBluetoothSetting returns a new BluetoothSetting controller for use.
func NewBluetoothSetting(adapter *adapter.Adapter1, adapterID string) *BluetoothSetting {
	return &BluetoothSetting{
		adapter:   adapter,
		adapterID: adapterID,
		devices:   []BluetoothDevice{},
	}
}

// GetDevices returns the list of available Bluetooth devices. This list is cached.
func (bs *BluetoothSetting) GetDevices() []BluetoothDevice {
	return bs.devices
}

// ConnectDevice requests that the specified Bluetooth device be connected.
func (bs *BluetoothSetting) ConnectDevice(dev BluetoothDevice) error {
	if dev.Connected() {
		return nil
	}

	if dev.btDevice == nil {
		return errors.New("device reference missing")
	} else if dev.btDevice.Properties == nil {
		return errors.New("device properties reference missing")
	}

	if !dev.btDevice.Properties.Paired || !dev.btDevice.Properties.Trusted {
		err := dev.btDevice.Pair()
		if err != nil {
			log.Printf("error pairing %s: %s\n", dev.Address, err.Error())
			return err
		}

		if err := agent.SetTrusted(bs.adapterID, dev.btDevice.Path()); err != nil {
			log.Printf("error trusting bluetooth device: %s\n", err.Error())
		}
	}

	err := dev.btDevice.Connect()
	if err != nil {
		log.Printf("error connecting to %s: %s\n", dev.Address, err.Error())
		return err
	}

	return nil
}

// RefreshDevices refreshes the list of Bluetooth devices. This will run at most 5 seconds
func (bs *BluetoothSetting) RefreshDevices(ctx context.Context) error {
	// Reset the device list
	bs.devices = nil

	devices, err := bs.adapter.GetDevices()
	if err != nil {
		log.Printf("error getting list of devices from adapter: %s\n", err.Error())
		return err
	}

	for _, d := range devices {
		if d == nil || d.Properties == nil {
			continue
		}

		bs.devices = append(bs.devices, BluetoothDevice{
			Address:  d.Properties.Address,
			Name:     d.Properties.Name,
			btDevice: d,
		})
	}

	discovery, discoverCancel, err := bs.startDiscovery()
	if err != nil {
		if isBluetoothDiscoveryInProgress(err) {
			log.Printf("bluetooth discovery already in progress; using known devices only\n")
			return nil
		}

		log.Printf("error starting to discover bluetooth devices: %s\n", err.Error())
		return err
	}
	defer discoverCancel()

	refreshCtx, timeoutCancel := context.WithTimeout(ctx, bluetoothRefreshTimeout)
	defer timeoutCancel()

	for {
		select {
		case discoveredDevice := <-discovery:
			d, err := device.NewDevice1(discoveredDevice.Path)
			if err != nil {
				log.Printf("error creating device from discovered path %s\n", err.Error())
				return err
			}

			if d == nil || d.Properties == nil {
				continue
			}

			bs.devices = append(bs.devices, BluetoothDevice{
				Address:  d.Properties.Address,
				Name:     d.Properties.Name,
				btDevice: d,
			})

		case <-refreshCtx.Done():
			return nil
		}
	}
}

func (bs *BluetoothSetting) startDiscovery() (<-chan *adapter.DeviceDiscovered, func(), error) {
	if err := bs.adapter.SetPairable(false); err != nil {
		return nil, nil, err
	}
	if err := bs.adapter.SetDiscoverable(false); err != nil {
		return nil, nil, err
	}
	if err := bs.adapter.SetPowered(true); err != nil {
		return nil, nil, err
	}
	if err := bs.adapter.SetDiscoveryFilter(map[string]interface{}{}); err != nil {
		return nil, nil, err
	}
	if err := bs.adapter.StartDiscovery(); err != nil {
		return nil, nil, err
	}

	discovery, discoveryCancel, err := bs.adapter.OnDeviceDiscovered()
	if err != nil {
		_ = bs.adapter.StopDiscovery()
		return nil, nil, err
	}

	cancel := func() {
		if err := bs.adapter.StopDiscovery(); err != nil && !isBluetoothDiscoveryInProgress(err) {
			log.Printf("error stopping bluetooth discovery: %s\n", err.Error())
		}
		discoveryCancel()
	}

	return discovery, cancel, nil
}

func isBluetoothDiscoveryInProgress(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Operation already in progress")
}
