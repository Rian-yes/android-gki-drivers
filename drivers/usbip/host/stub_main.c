// SPDX-License-Identifier: GPL-2.0+
/*
 * Copyright (C) 2003-2008 Takahiro Hirofuchi
 *
 * Android GKI 5.15 port:
 * - Uses usb_register() / usb_deregister() (interface-level usb_driver)
 *   instead of unexported usb_register_device_driver / usb_deregister_device_driver.
 * - Replaces unexported sgl_alloc / sgl_free with order-0 page helpers
 *   (stub_sgl_alloc / stub_sgl_free) using KMI-exported __alloc_pages/__free_pages.
 * - Strips trailing whitespace/newlines in match_busid_store and rebind_store.
 * - Rebinds interfaces of composite devices safely with usb_get_dev/usb_put_dev.
 */

#include <linux/atomic.h>
#include <linux/device.h>
#include <linux/gfp.h>
#include <linux/math64.h>
#include <linux/mm.h>
#include <linux/module.h>
#include <linux/scatterlist.h>
#include <linux/string.h>

#include "usbip_common.h"
#include "stub.h"

#define DRIVER_AUTHOR "Takahiro Hirofuchi"
#define DRIVER_DESC "USB/IP Host Driver (Android GKI usb_driver port)"

struct kmem_cache *stub_priv_cache;
atomic_t stub_unloading = ATOMIC_INIT(0);

/*
 * busid_tables defines matching busids that usbip can grab. A user can change
 * dynamically what device is locally used and what device is exported to a
 * remote host.
 */
#define MAX_BUSID 16
static struct bus_id_priv busid_table[MAX_BUSID];
static DEFINE_SPINLOCK(busid_table_lock);

static void init_busid_table(void)
{
	int i;

	/*
	 * This also sets the bus_table[i].status to
	 * STUB_BUSID_OTHER, which is 0.
	 */
	memset(busid_table, 0, sizeof(busid_table));

	for (i = 0; i < MAX_BUSID; i++)
		spin_lock_init(&busid_table[i].busid_lock);
}

/* Strip trailing newline / whitespace so shell `echo` works cleanly. */
static void strip_trailing_ws(char *s)
{
	size_t len = strlen(s);

	while (len > 0 && (s[len - 1] == '\n' || s[len - 1] == '\r' ||
			   s[len - 1] == ' '  || s[len - 1] == '\t')) {
		s[len - 1] = '\0';
		len--;
	}
}

/*
 * Find the index of the busid by name.
 * Must be called with busid_table_lock held.
 */
static int get_busid_idx(const char *busid)
{
	int i;
	int idx = -1;

	for (i = 0; i < MAX_BUSID; i++) {
		spin_lock(&busid_table[i].busid_lock);
		if (busid_table[i].name[0])
			if (!strncmp(busid_table[i].name, busid, BUSID_SIZE)) {
				idx = i;
				spin_unlock(&busid_table[i].busid_lock);
				break;
			}
		spin_unlock(&busid_table[i].busid_lock);
	}
	return idx;
}

/* Returns holding busid_lock. Should call put_busid_priv() to unlock */
struct bus_id_priv *get_busid_priv(const char *busid)
{
	int idx;
	struct bus_id_priv *bid = NULL;

	spin_lock(&busid_table_lock);
	idx = get_busid_idx(busid);
	if (idx >= 0) {
		bid = &(busid_table[idx]);
		/* get busid_lock before returning */
		spin_lock(&bid->busid_lock);
	}
	spin_unlock(&busid_table_lock);

	return bid;
}

void put_busid_priv(struct bus_id_priv *bid)
{
	if (bid)
		spin_unlock(&bid->busid_lock);
}

static int add_match_busid(char *busid)
{
	int i;
	int ret = -1;

	if (!busid[0])
		return -EINVAL;

	spin_lock(&busid_table_lock);
	/* already registered? */
	if (get_busid_idx(busid) >= 0) {
		ret = 0;
		goto out;
	}

	for (i = 0; i < MAX_BUSID; i++) {
		spin_lock(&busid_table[i].busid_lock);
		if (!busid_table[i].name[0]) {
			strscpy(busid_table[i].name, busid, BUSID_SIZE);
			if ((busid_table[i].status != STUB_BUSID_ALLOC) &&
			    (busid_table[i].status != STUB_BUSID_REMOV))
				busid_table[i].status = STUB_BUSID_ADDED;
			ret = 0;
			spin_unlock(&busid_table[i].busid_lock);
			break;
		}
		spin_unlock(&busid_table[i].busid_lock);
	}

out:
	spin_unlock(&busid_table_lock);

	return ret;
}

int del_match_busid(char *busid)
{
	int idx;
	int ret = -1;
	struct usb_device *udev_to_put = NULL;

	spin_lock(&busid_table_lock);
	idx = get_busid_idx(busid);
	if (idx < 0)
		goto out;

	/* found */
	ret = 0;

	spin_lock(&busid_table[idx].busid_lock);

	if (busid_table[idx].status == STUB_BUSID_OTHER) {
		memset(busid_table[idx].name, 0, BUSID_SIZE);
		udev_to_put = busid_table[idx].udev;
		busid_table[idx].udev = NULL;
	}

	if ((busid_table[idx].status != STUB_BUSID_OTHER) &&
	    (busid_table[idx].status != STUB_BUSID_ADDED))
		busid_table[idx].status = STUB_BUSID_REMOV;

	spin_unlock(&busid_table[idx].busid_lock);
out:
	spin_unlock(&busid_table_lock);

	if (udev_to_put)
		usb_put_dev(udev_to_put);

	return ret;
}

static ssize_t match_busid_show(struct device_driver *drv, char *buf)
{
	int i;
	char *out = buf;

	spin_lock(&busid_table_lock);
	for (i = 0; i < MAX_BUSID; i++) {
		spin_lock(&busid_table[i].busid_lock);
		if (busid_table[i].name[0])
			out += sprintf(out, "%s ", busid_table[i].name);
		spin_unlock(&busid_table[i].busid_lock);
	}
	spin_unlock(&busid_table_lock);
	out += sprintf(out, "\n");

	return out - buf;
}

static ssize_t match_busid_store(struct device_driver *dev, const char *buf,
				 size_t count)
{
	ssize_t len;
	char busid[BUSID_SIZE];

	if (count < 5)
		return -EINVAL;

	/* busid needs to include \0 termination */
	len = strlcpy(busid, buf + 4, BUSID_SIZE);
	if (len >= sizeof(busid))
		return -EINVAL;

	strip_trailing_ws(busid);
	if (!busid[0])
		return -EINVAL;

	if (!strncmp(buf, "add ", 4)) {
		if (add_match_busid(busid) < 0)
			return -ENOMEM;

		pr_debug("add busid %s\n", busid);
		return count;
	}

	if (!strncmp(buf, "del ", 4)) {
		if (del_match_busid(busid) < 0)
			return -ENODEV;

		pr_debug("del busid %s\n", busid);
		return count;
	}

	return -EINVAL;
}
static DRIVER_ATTR_RW(match_busid);

/*
 * Rebind all unbound interfaces of busid_priv->udev back to their stock
 * USB class drivers (usb-storage, usbhid, cdc_acm, etc.).
 */
static int do_rebind(char *busid, struct bus_id_priv *busid_priv)
{
	struct usb_device *udev;
	struct usb_host_config *actconfig;
	int i, ret = 0;

	spin_lock(&busid_priv->busid_lock);
	udev = busid_priv->udev;
	if (udev)
		usb_get_dev(udev);
	spin_unlock(&busid_priv->busid_lock);

	if (!udev)
		return 0;

	if (udev->state == USB_STATE_NOTATTACHED) {
		usb_put_dev(udev);
		return 0;
	}

	/*
	 * device_attach() on USB interfaces requires holding the parent lock
	 * (the usb_device itself).
	 */
	device_lock(&udev->dev);
	actconfig = udev->actconfig;
	if (actconfig) {
		for (i = 0; i < actconfig->desc.bNumInterfaces; i++) {
			struct usb_interface *intf = actconfig->interface[i];
			int r;

			if (!intf || intf->dev.driver)
				continue;
			r = device_attach(&intf->dev);
			if (r < 0) {
				dev_err(&intf->dev,
					"rebind failed for %s (%d)\n",
					dev_name(&intf->dev), r);
				ret = r;
			}
		}
	}
	device_unlock(&udev->dev);

	usb_put_dev(udev);
	return ret;
}

static void stub_device_rebind(void)
{
#if IS_MODULE(CONFIG_USBIP_HOST) || defined(MODULE)
	struct bus_id_priv *busid_priv;
	int i;

	/* update status to STUB_BUSID_OTHER so probe ignores the device */
	spin_lock(&busid_table_lock);
	for (i = 0; i < MAX_BUSID; i++) {
		spin_lock(&busid_table[i].busid_lock);
		if (busid_table[i].name[0] &&
		    busid_table[i].shutdown_busid) {
			busid_table[i].status = STUB_BUSID_OTHER;
		}
		spin_unlock(&busid_table[i].busid_lock);
	}
	spin_unlock(&busid_table_lock);

	/* now run rebind - no need to hold locks. driver files are removed */
	for (i = 0; i < MAX_BUSID; i++) {
		bool need_rebind;

		spin_lock(&busid_table[i].busid_lock);
		need_rebind = busid_table[i].name[0] &&
			      busid_table[i].shutdown_busid;
		spin_unlock(&busid_table[i].busid_lock);

		if (need_rebind) {
			busid_priv = &(busid_table[i]);
			do_rebind(busid_table[i].name, busid_priv);
		}
	}
#endif
}

static void release_all_busid_udevs(void)
{
	int i;

	for (i = 0; i < MAX_BUSID; i++) {
		struct usb_device *udev;

		spin_lock(&busid_table[i].busid_lock);
		udev = busid_table[i].udev;
		busid_table[i].udev = NULL;
		spin_unlock(&busid_table[i].busid_lock);

		if (udev)
			usb_put_dev(udev);
	}
}

static ssize_t rebind_store(struct device_driver *dev, const char *buf,
			    size_t count)
{
	int ret;
	size_t len;
	char busid[BUSID_SIZE];
	struct bus_id_priv *bid;

	/* buf length should be less than BUSID_SIZE */
	len = strnlen(buf, BUSID_SIZE);
	if (len >= BUSID_SIZE)
		return -EINVAL;

	strlcpy(busid, buf, BUSID_SIZE);
	strip_trailing_ws(busid);
	if (!busid[0])
		return -EINVAL;

	bid = get_busid_priv(busid);
	if (!bid)
		return -ENODEV;

	/* mark the device for deletion so probe ignores it during rescan */
	bid->status = STUB_BUSID_OTHER;
	/* release the busid lock */
	put_busid_priv(bid);

	ret = do_rebind(busid, bid);
	if (ret < 0)
		return ret;

	/* delete device from busid_table */
	del_match_busid(busid);

	return count;
}

static DRIVER_ATTR_WO(rebind);

/*
 * KMI-safe replacements for unexported sgl_alloc() / sgl_free().
 * Uses order-0 pages to stay resilient on fragmented Android RAM.
 */
#define STUB_SGL_MAX_BYTES (64ULL * 1024 * 1024)

struct scatterlist *stub_sgl_alloc(unsigned long long length, gfp_t gfp,
				   unsigned int *nent_p)
{
	struct scatterlist *sgl;
	unsigned int nents, i;
	unsigned long long remaining = length;

	if (!length || length > STUB_SGL_MAX_BYTES)
		return NULL;

	nents = DIV_ROUND_UP_ULL(length, PAGE_SIZE);
	sgl = kmalloc_array(nents, sizeof(*sgl), gfp);
	if (!sgl)
		return NULL;

	sg_init_table(sgl, nents);

	for (i = 0; i < nents; i++) {
		struct page *page = alloc_page(gfp);
		unsigned int chunk;

		if (!page) {
			stub_sgl_free(sgl, i);
			return NULL;
		}
		chunk = (unsigned int)min_t(unsigned long long,
					    remaining, PAGE_SIZE);
		sg_set_page(&sgl[i], page, chunk, 0);
		remaining -= chunk;
	}

	if (nent_p)
		*nent_p = nents;

	return sgl;
}

void stub_sgl_free(struct scatterlist *sgl, unsigned int nents)
{
	unsigned int i;

	if (!sgl)
		return;

	for (i = 0; i < nents; i++) {
		struct page *page = sg_page(&sgl[i]);

		if (page)
			__free_page(page);
	}
	kfree(sgl);
}

static struct stub_priv *stub_priv_pop_from_listhead(struct list_head *listhead)
{
	struct stub_priv *priv, *tmp;

	list_for_each_entry_safe(priv, tmp, listhead, list) {
		list_del_init(&priv->list);
		return priv;
	}

	return NULL;
}

void stub_free_priv_and_urb(struct stub_priv *priv)
{
	struct urb *urb;
	int i;

	for (i = 0; i < priv->num_urbs; i++) {
		urb = priv->urbs[i];

		if (!urb)
			continue;

		kfree(urb->setup_packet);
		urb->setup_packet = NULL;

		if (urb->transfer_buffer && !priv->sgl) {
			kfree(urb->transfer_buffer);
			urb->transfer_buffer = NULL;
		}

		if (urb->num_sgs) {
			stub_sgl_free(urb->sg, urb->num_sgs);
			urb->sg = NULL;
			urb->num_sgs = 0;
		}

		usb_free_urb(urb);
	}
	if (!list_empty(&priv->list))
		list_del(&priv->list);
	if (priv->sgl) {
		stub_sgl_free(priv->sgl, priv->sgl_nents);
		priv->sgl = NULL;
		priv->sgl_nents = 0;
	}
	kfree(priv->urbs);
	kmem_cache_free(stub_priv_cache, priv);
}

static struct stub_priv *stub_priv_pop(struct stub_device *sdev)
{
	unsigned long flags;
	struct stub_priv *priv;

	spin_lock_irqsave(&sdev->priv_lock, flags);

	priv = stub_priv_pop_from_listhead(&sdev->priv_init);
	if (priv)
		goto done;

	priv = stub_priv_pop_from_listhead(&sdev->priv_tx);
	if (priv)
		goto done;

	priv = stub_priv_pop_from_listhead(&sdev->priv_free);

done:
	spin_unlock_irqrestore(&sdev->priv_lock, flags);

	return priv;
}

void stub_device_cleanup_urbs(struct stub_device *sdev)
{
	struct stub_priv *priv;
	int i;

	dev_dbg(&sdev->udev->dev, "Stub device cleaning up urbs\n");

	while ((priv = stub_priv_pop(sdev))) {
		for (i = 0; i < priv->num_urbs; i++) {
			if (priv->urbs[i])
				usb_kill_urb(priv->urbs[i]);
		}

		stub_free_priv_and_urb(priv);
	}
}

static int __init usbip_host_init(void)
{
	int ret;

	atomic_set(&stub_unloading, 0);
	init_busid_table();

	stub_priv_cache = KMEM_CACHE(stub_priv, SLAB_HWCACHE_ALIGN);
	if (!stub_priv_cache) {
		pr_err("kmem_cache_create failed\n");
		return -ENOMEM;
	}

	ret = usb_register(&stub_driver);
	if (ret) {
		pr_err("usb_register failed %d\n", ret);
		goto err_usb_register;
	}

	ret = driver_create_file(&stub_driver.drvwrap.driver,
				 &driver_attr_match_busid);
	if (ret) {
		pr_err("driver_create_file match_busid failed %d\n", ret);
		goto err_create_match;
	}

	ret = driver_create_file(&stub_driver.drvwrap.driver,
				 &driver_attr_rebind);
	if (ret) {
		pr_err("driver_create_file rebind failed %d\n", ret);
		goto err_create_rebind;
	}

	pr_info("usbip-host (GKI usb_driver port) registered\n");
	return 0;

err_create_rebind:
	driver_remove_file(&stub_driver.drvwrap.driver,
			   &driver_attr_match_busid);
err_create_match:
	usb_deregister(&stub_driver);
err_usb_register:
	kmem_cache_destroy(stub_priv_cache);
	return ret;
}

static void __exit usbip_host_exit(void)
{
	atomic_set(&stub_unloading, 1);

	driver_remove_file(&stub_driver.drvwrap.driver,
			   &driver_attr_match_busid);

	driver_remove_file(&stub_driver.drvwrap.driver,
			   &driver_attr_rebind);

	/*
	 * deregister() calls stub_disconnect() for all bound interfaces.
	 * Because stub_unloading is set, stub_disconnect() will not call
	 * usb_driver_release_interface() re-entrantly.
	 */
	usb_deregister(&stub_driver);

	/* initiate scan to re-attach unbound interfaces to stock drivers */
	stub_device_rebind();

	release_all_busid_udevs();
	kmem_cache_destroy(stub_priv_cache);
}

module_init(usbip_host_init);
module_exit(usbip_host_exit);

MODULE_AUTHOR(DRIVER_AUTHOR);
MODULE_DESCRIPTION(DRIVER_DESC);
MODULE_LICENSE("GPL");
