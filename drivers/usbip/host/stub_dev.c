// SPDX-License-Identifier: GPL-2.0+
/*
 * Copyright (C) 2003-2008 Takahiro Hirofuchi
 *
 * Android GKI 5.15 port:
 * - Implements struct usb_driver (per-interface binding) instead of
 *   struct usb_device_driver (whole-device binding).
 * - Claims sibling interfaces on composite devices using
 *   usb_driver_claim_interface(), with kref-guarded teardown to prevent
 *   double-free / use-after-free regardless of disconnect order.
 * - Drops unexported usb_hub_claim_port / usb_hub_release_port calls.
 * - Exposes usbip_status, usbip_sockfd, usbip_debug on the primary interface
 *   only via sysfs_create_group / sysfs_remove_group.
 * - Adds pre_reset / post_reset so usb_reset_device() does not unbind the
 *   driver and deadlock stub_rx.
 * - Fixes missing mutex_lock on the stub down path in usbip_sockfd_store.
 */

#include <linux/device.h>
#include <linux/file.h>
#include <linux/kthread.h>
#include <linux/module.h>
#include <linux/sysfs.h>

#include "usbip_common.h"
#include "stub.h"

/*
 * usbip_status shows the status of usbip-host as long as this driver is bound
 * to the target primary interface.
 */
static ssize_t usbip_status_show(struct device *dev,
				 struct device_attribute *attr, char *buf)
{
	struct usb_interface *intf = to_usb_interface(dev);
	struct stub_device *sdev = usb_get_intfdata(intf);
	int status;

	if (!sdev) {
		dev_err(dev, "sdev is null\n");
		return -ENODEV;
	}

	spin_lock_irq(&sdev->ud.lock);
	status = sdev->ud.status;
	spin_unlock_irq(&sdev->ud.lock);

	return snprintf(buf, PAGE_SIZE, "%d\n", status);
}
static DEVICE_ATTR_RO(usbip_status);

/*
 * usbip_sockfd gets a socket descriptor of an established TCP connection that
 * is used to transfer usbip requests by kernel threads. -1 is a magic number
 * by which usbip connection is finished.
 */
static ssize_t usbip_sockfd_store(struct device *dev,
				  struct device_attribute *attr,
				  const char *buf, size_t count)
{
	struct usb_interface *intf = to_usb_interface(dev);
	struct stub_device *sdev = usb_get_intfdata(intf);
	int sockfd = 0;
	struct socket *socket;
	int rv;
	struct task_struct *tcp_rx = NULL;
	struct task_struct *tcp_tx = NULL;

	if (!sdev) {
		dev_err(dev, "sdev is null\n");
		return -ENODEV;
	}

	rv = sscanf(buf, "%d", &sockfd);
	if (rv != 1)
		return -EINVAL;

	if (sockfd != -1) {
		int err;

		dev_info(dev, "stub up\n");

		mutex_lock(&sdev->ud.sysfs_lock);
		spin_lock_irq(&sdev->ud.lock);

		if (sdev->ud.status != SDEV_ST_AVAILABLE) {
			dev_err(dev, "not ready\n");
			goto err;
		}

		socket = sockfd_lookup(sockfd, &err);
		if (!socket) {
			dev_err(dev, "failed to lookup sock\n");
			goto err;
		}

		if (socket->type != SOCK_STREAM) {
			dev_err(dev, "Expecting SOCK_STREAM - found %d\n",
				socket->type);
			goto sock_err;
		}

		/* unlock and create threads and get tasks */
		spin_unlock_irq(&sdev->ud.lock);
		tcp_rx = kthread_create(stub_rx_loop, &sdev->ud, "stub_rx");
		if (IS_ERR(tcp_rx)) {
			sockfd_put(socket);
			goto unlock_mutex;
		}
		tcp_tx = kthread_create(stub_tx_loop, &sdev->ud, "stub_tx");
		if (IS_ERR(tcp_tx)) {
			kthread_stop(tcp_rx);
			sockfd_put(socket);
			goto unlock_mutex;
		}

		/* get task structs now */
		get_task_struct(tcp_rx);
		get_task_struct(tcp_tx);

		/* lock and update sdev->ud state */
		spin_lock_irq(&sdev->ud.lock);
		sdev->ud.tcp_socket = socket;
		sdev->ud.sockfd = sockfd;
		sdev->ud.tcp_rx = tcp_rx;
		sdev->ud.tcp_tx = tcp_tx;
		sdev->ud.status = SDEV_ST_USED;
		spin_unlock_irq(&sdev->ud.lock);

		wake_up_process(sdev->ud.tcp_rx);
		wake_up_process(sdev->ud.tcp_tx);

		mutex_unlock(&sdev->ud.sysfs_lock);

	} else {
		dev_info(dev, "stub down\n");

		mutex_lock(&sdev->ud.sysfs_lock);
		spin_lock_irq(&sdev->ud.lock);
		if (sdev->ud.status != SDEV_ST_USED)
			goto err;

		spin_unlock_irq(&sdev->ud.lock);

		usbip_event_add(&sdev->ud, SDEV_EVENT_DOWN);
		mutex_unlock(&sdev->ud.sysfs_lock);
	}

	return count;

sock_err:
	sockfd_put(socket);
err:
	spin_unlock_irq(&sdev->ud.lock);
unlock_mutex:
	mutex_unlock(&sdev->ud.sysfs_lock);
	return -EINVAL;
}
static DEVICE_ATTR_WO(usbip_sockfd);

static struct attribute *usbip_attrs[] = {
	&dev_attr_usbip_status.attr,
	&dev_attr_usbip_sockfd.attr,
	&dev_attr_usbip_debug.attr,
	NULL,
};

static const struct attribute_group usbip_group = {
	.attrs = usbip_attrs,
};

static void stub_shutdown_connection(struct usbip_device *ud)
{
	struct stub_device *sdev = container_of(ud, struct stub_device, ud);

	if (ud->tcp_socket) {
		dev_dbg(&sdev->udev->dev, "shutdown sockfd %d\n", ud->sockfd);
		kernel_sock_shutdown(ud->tcp_socket, SHUT_RDWR);
	}

	/* 1. stop threads */
	if (ud->tcp_rx) {
		kthread_stop_put(ud->tcp_rx);
		ud->tcp_rx = NULL;
	}
	if (ud->tcp_tx) {
		kthread_stop_put(ud->tcp_tx);
		ud->tcp_tx = NULL;
	}

	/*
	 * 2. close the socket
	 *
	 * tcp_socket is freed after threads are killed so that usbip_xmit does
	 * not touch NULL socket.
	 */
	if (ud->tcp_socket) {
		sockfd_put(ud->tcp_socket);
		ud->tcp_socket = NULL;
		ud->sockfd = -1;
	}

	/* 3. free used data */
	stub_device_cleanup_urbs(sdev);

	/* 4. free stub_unlink */
	{
		unsigned long flags;
		struct stub_unlink *unlink, *tmp;

		spin_lock_irqsave(&sdev->priv_lock, flags);
		list_for_each_entry_safe(unlink, tmp, &sdev->unlink_tx, list) {
			list_del(&unlink->list);
			kfree(unlink);
		}
		list_for_each_entry_safe(unlink, tmp, &sdev->unlink_free,
					 list) {
			list_del(&unlink->list);
			kfree(unlink);
		}
		spin_unlock_irqrestore(&sdev->priv_lock, flags);
	}
}

static void stub_device_reset(struct usbip_device *ud)
{
	struct stub_device *sdev = container_of(ud, struct stub_device, ud);
	struct usb_device *udev = sdev->udev;
	int ret;

	dev_dbg(&udev->dev, "device reset\n");

	ret = usb_lock_device_for_reset(udev, NULL);
	if (ret < 0) {
		dev_err(&udev->dev, "lock for reset failed %d\n", ret);
		spin_lock_irq(&ud->lock);
		ud->status = SDEV_ST_ERROR;
		spin_unlock_irq(&ud->lock);
		return;
	}

	/* try to reset the device */
	ret = usb_reset_device(udev);
	usb_unlock_device(udev);

	spin_lock_irq(&ud->lock);
	if (ret) {
		dev_err(&udev->dev, "device reset failed %d\n", ret);
		ud->status = SDEV_ST_ERROR;
	} else {
		dev_info(&udev->dev, "device reset\n");
		ud->status = SDEV_ST_AVAILABLE;
	}
	spin_unlock_irq(&ud->lock);
}

static void stub_device_unusable(struct usbip_device *ud)
{
	spin_lock_irq(&ud->lock);
	ud->status = SDEV_ST_ERROR;
	spin_unlock_irq(&ud->lock);
}

/**
 * stub_device_alloc - allocate a new stub_device struct
 * @udev: usb_device of a new device
 * @intf: primary usb_interface being probed
 */
static struct stub_device *stub_device_alloc(struct usb_device *udev,
					     struct usb_interface *intf)
{
	struct stub_device *sdev;
	int busnum = udev->bus->busnum;
	int devnum = udev->devnum;

	dev_dbg(&udev->dev, "allocating stub device\n");

	sdev = kzalloc(sizeof(struct stub_device), GFP_KERNEL);
	if (!sdev)
		return NULL;

	sdev->udev = usb_get_dev(udev);
	sdev->primary_intf = intf;
	sdev->bound_intfs = 1;
	kref_init(&sdev->kref);

	/*
	 * devid is defined with devnum when this driver is first allocated.
	 * devnum may change later if a device is reset. However, devid never
	 * changes during a usbip connection.
	 */
	sdev->devid		= (busnum << 16) | devnum;
	sdev->ud.side		= USBIP_STUB;
	sdev->ud.status		= SDEV_ST_AVAILABLE;
	spin_lock_init(&sdev->ud.lock);
	mutex_init(&sdev->ud.sysfs_lock);
	sdev->ud.tcp_socket	= NULL;
	sdev->ud.sockfd		= -1;

	INIT_LIST_HEAD(&sdev->priv_init);
	INIT_LIST_HEAD(&sdev->priv_tx);
	INIT_LIST_HEAD(&sdev->priv_free);
	INIT_LIST_HEAD(&sdev->unlink_free);
	INIT_LIST_HEAD(&sdev->unlink_tx);
	spin_lock_init(&sdev->priv_lock);

	init_waitqueue_head(&sdev->tx_waitq);

	sdev->ud.eh_ops.shutdown = stub_shutdown_connection;
	sdev->ud.eh_ops.reset    = stub_device_reset;
	sdev->ud.eh_ops.unusable = stub_device_unusable;

	usbip_start_eh(&sdev->ud);

	dev_dbg(&udev->dev, "register new device\n");

	return sdev;
}

static void stub_device_release(struct kref *kref)
{
	struct stub_device *sdev = container_of(kref, struct stub_device, kref);

	usb_put_dev(sdev->udev);
	kfree(sdev);
}

static void shutdown_busid(struct stub_device *sdev)
{
	usbip_event_add(&sdev->ud, SDEV_EVENT_REMOVED);

	/* wait for the stop of the event handler */
	usbip_stop_eh(&sdev->ud);
}

/*
 * Wildcard id_table so manual match_busid + sysfs bind works without
 * requiring userspace to echo VID/PID into new_id first.
 * We intentionally do NOT call MODULE_DEVICE_TABLE(usb, stub_table) so
 * depmod/hotplug never auto-loads usbip-host.ko.
 * stub_probe() strictly rejects any device not listed in match_busid.
 */
static const struct usb_device_id stub_table[] = {
	{ .driver_info = 1 },
	{ }
};

static int stub_probe(struct usb_interface *intf,
		      const struct usb_device_id *id)
{
	struct usb_device *udev = interface_to_usbdev(intf);
	const char *udev_busid = dev_name(&udev->dev);
	struct bus_id_priv *busid_priv;
	struct stub_device *sdev = NULL;
	struct usb_host_config *actconfig;
	struct usb_interface *claimed[USB_MAXINTERFACES];
	int num_claimed = 0;
	int i, rc = 0;
	char save_status;

	dev_dbg(&intf->dev, "Enter probe (%s)\n", udev_busid);

	/* check we should claim or not by busid_table */
	busid_priv = get_busid_priv(udev_busid);
	if (!busid_priv || (busid_priv->status == STUB_BUSID_REMOV) ||
	    (busid_priv->status == STUB_BUSID_OTHER)) {
		dev_dbg(&intf->dev,
			"%s is not in match_busid table... skip!\n",
			udev_busid);
		put_busid_priv(busid_priv);
		return -ENODEV;
	}

	if (udev->descriptor.bDeviceClass == USB_CLASS_HUB ||
	    intf->cur_altsetting->desc.bInterfaceClass == USB_CLASS_HUB) {
		dev_dbg(&intf->dev, "%s is a usb hub... skip!\n", udev_busid);
		put_busid_priv(busid_priv);
		return -ENODEV;
	}

	if (!strcmp(udev->bus->bus_name, "vhci_hcd")) {
		dev_dbg(&intf->dev,
			"%s is attached on vhci_hcd... skip!\n", udev_busid);
		put_busid_priv(busid_priv);
		return -ENODEV;
	}

	if (busid_priv->sdev) {
		dev_dbg(&intf->dev,
			"%s already claimed by usbip-host... skip!\n",
			udev_busid);
		put_busid_priv(busid_priv);
		return -EBUSY;
	}

	put_busid_priv(busid_priv);

	/* Allocate outside busid_lock */
	sdev = stub_device_alloc(udev, intf);
	if (!sdev)
		return -ENOMEM;

	/* Re-check under lock to avoid race between two sibling probes */
	busid_priv = get_busid_priv(udev_busid);
	if (!busid_priv || (busid_priv->status == STUB_BUSID_REMOV) ||
	    (busid_priv->status == STUB_BUSID_OTHER)) {
		put_busid_priv(busid_priv);
		kref_put(&sdev->kref, stub_device_release);
		return -ENODEV;
	}
	if (busid_priv->sdev) {
		put_busid_priv(busid_priv);
		kref_put(&sdev->kref, stub_device_release);
		return -EBUSY;
	}

	dev_info(&intf->dev,
		 "usbip-host: register new device %s (bus %u dev %u, primary %s)\n",
		 udev_busid, udev->bus->busnum, udev->devnum,
		 dev_name(&intf->dev));

	busid_priv->shutdown_busid = 0;
	busid_priv->sdev = sdev;
	sdev->busid_priv = busid_priv;

	if (busid_priv->udev != udev) {
		struct usb_device *old_udev = busid_priv->udev;

		busid_priv->udev = usb_get_dev(udev);
		save_status = busid_priv->status;
		busid_priv->status = STUB_BUSID_ALLOC;
		put_busid_priv(busid_priv);
		if (old_udev)
			usb_put_dev(old_udev);
	} else {
		save_status = busid_priv->status;
		busid_priv->status = STUB_BUSID_ALLOC;
		put_busid_priv(busid_priv);
	}

	usb_set_intfdata(intf, sdev);

	/*
	 * Create usbip_status, usbip_sockfd, usbip_debug on primary_intf only.
	 */
	rc = sysfs_create_group(&intf->dev.kobj, &usbip_group);
	if (rc) {
		dev_err(&intf->dev, "sysfs_create_group failed (%d)\n", rc);
		goto err_sysfs;
	}
	sdev->sysfs_created = true;

	/*
	 * Claim all sibling interfaces in the active configuration so no other
	 * kernel class driver owns part of this composite device.
	 * Note: usb_probe_interface() already holds device_lock(&udev->dev).
	 */
	actconfig = udev->actconfig;
	if (actconfig) {
		for (i = 0; i < actconfig->desc.bNumInterfaces; i++) {
			struct usb_interface *sib = actconfig->interface[i];

			if (!sib || sib == intf)
				continue;

			if (sib->dev.driver) {
				dev_err(&intf->dev,
					"sibling interface %s still bound to driver %s; unbind it first\n",
					dev_name(&sib->dev),
					sib->dev.driver->name);
				rc = -EBUSY;
				goto err_claim;
			}

			spin_lock(&busid_priv->busid_lock);
			sdev->claimed_intfs[sdev->num_claimed++] = sib;
			sdev->bound_intfs++;
			kref_get(&sdev->kref);
			spin_unlock(&busid_priv->busid_lock);

			rc = usb_driver_claim_interface(&stub_driver, sib, sdev);
			if (rc) {
				dev_err(&intf->dev,
					"failed to claim sibling %s (%d)\n",
					dev_name(&sib->dev), rc);
				spin_lock(&busid_priv->busid_lock);
				sdev->claimed_intfs[--sdev->num_claimed] = NULL;
				sdev->bound_intfs--;
				spin_unlock(&busid_priv->busid_lock);
				kref_put(&sdev->kref, stub_device_release);
				goto err_claim;
			}
			claimed[num_claimed++] = sib;
		}
	}

	return 0;

err_claim:
	for (i = 0; i < num_claimed; i++) {
		spin_lock(&busid_priv->busid_lock);
		sdev->disconnecting = true;
		spin_unlock(&busid_priv->busid_lock);
		usb_driver_release_interface(&stub_driver, claimed[i]);
	}
	if (sdev->sysfs_created) {
		sysfs_remove_group(&intf->dev.kobj, &usbip_group);
		sdev->sysfs_created = false;
	}
err_sysfs:
	usb_set_intfdata(intf, NULL);

	spin_lock(&busid_priv->busid_lock);
	busid_priv->sdev = NULL;
	busid_priv->status = save_status;
	spin_unlock(&busid_priv->busid_lock);

	kref_put(&sdev->kref, stub_device_release);
	return rc;
}

static void stub_disconnect(struct usb_interface *intf)
{
	struct usb_device *udev = interface_to_usbdev(intf);
	struct stub_device *sdev = usb_get_intfdata(intf);
	struct bus_id_priv *busid_priv;
	struct usb_interface *to_release[USB_MAXINTERFACES];
	int num_to_release = 0;
	bool do_shutdown = false;
	int i, remaining;

	dev_dbg(&intf->dev, "Enter disconnect (%s)\n", dev_name(&intf->dev));

	if (!sdev)
		return;

	usb_set_intfdata(intf, NULL);
	busid_priv = sdev->busid_priv;

	if (intf == sdev->primary_intf) {
		if (sdev->sysfs_created) {
			sysfs_remove_group(&intf->dev.kobj, &usbip_group);
			sdev->sysfs_created = false;
		}
		sdev->primary_intf = NULL;
	}

	/* If usb reset is called from event handler */
	if (usbip_in_eh(current)) {
		dev_dbg(&intf->dev, "disconnect during eh reset\n");
		return;
	}

	spin_lock(&busid_priv->busid_lock);

	/* Remove this interface from claimed_intfs[] if present */
	for (i = 0; i < sdev->num_claimed; i++) {
		if (sdev->claimed_intfs[i] == intf) {
			sdev->claimed_intfs[i] = NULL;
			break;
		}
	}

	if (!sdev->disconnecting) {
		sdev->disconnecting = true;
		do_shutdown = true;

		if (!busid_priv->shutdown_busid)
			busid_priv->shutdown_busid = 1;

		/*
		 * Snapshot any sibling interfaces we should release after
		 * dropping busid_lock. Skip if we're inside usb_deregister()
		 * (rmmod) or if the physical device is already gone.
		 */
		if (!atomic_read(&stub_unloading) &&
		    udev->state != USB_STATE_NOTATTACHED) {
			for (i = 0; i < sdev->num_claimed; i++) {
				if (sdev->claimed_intfs[i]) {
					to_release[num_to_release++] =
						sdev->claimed_intfs[i];
					sdev->claimed_intfs[i] = NULL;
				}
			}
		}
	}

	remaining = --sdev->bound_intfs;
	if (remaining == 0) {
		busid_priv->sdev = NULL;
		if (busid_priv->status == STUB_BUSID_ALLOC)
			busid_priv->status = STUB_BUSID_ADDED;
	}

	spin_unlock(&busid_priv->busid_lock);

	if (do_shutdown)
		shutdown_busid(sdev);

	/*
	 * Release sibling interfaces (or primary if a sibling disconnected
	 * first on manual unbind). Our own kref reference stays alive until
	 * kref_put() below so nested stub_disconnect() calls cannot free sdev
	 * out from under us.
	 */
	for (i = 0; i < num_to_release; i++)
		usb_driver_release_interface(&stub_driver, to_release[i]);

	kref_put(&sdev->kref, stub_device_release);
}

static int stub_pre_reset(struct usb_interface *intf)
{
	dev_dbg(&intf->dev, "stub_pre_reset\n");
	return 0;
}

static int stub_post_reset(struct usb_interface *intf)
{
	dev_dbg(&intf->dev, "stub_post_reset\n");
	return 0;
}

#ifdef CONFIG_PM
static int stub_suspend(struct usb_interface *intf, pm_message_t message)
{
	dev_dbg(&intf->dev, "stub_suspend\n");
	return 0;
}

static int stub_resume(struct usb_interface *intf)
{
	dev_dbg(&intf->dev, "stub_resume\n");
	return 0;
}
#endif /* CONFIG_PM */

struct usb_driver stub_driver = {
	.name			= "usbip-host",
	.probe			= stub_probe,
	.disconnect		= stub_disconnect,
	.pre_reset		= stub_pre_reset,
	.post_reset		= stub_post_reset,
#ifdef CONFIG_PM
	.suspend		= stub_suspend,
	.resume			= stub_resume,
#endif
	.id_table		= stub_table,
	.supports_autosuspend	= 0,
};
