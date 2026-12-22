#import "appkit_darwin.h"

static CGFloat primaryHeight(void) {
	NSArray<NSScreen *> *screens = NSScreen.screens;
	return screens.count > 0 ? screens[0].frame.size.height : 0;
}

NSRect mrCocoaRect(MRRect r) {
	return NSMakeRect(r.x, primaryHeight() - r.y - r.h, r.w, r.h);
}

MRRect mrQuartzRect(NSRect r) {
	MRRect q = {r.origin.x, primaryHeight() - r.origin.y - r.size.height, r.size.width, r.size.height};
	return q;
}

NSColor *mrColor(uint32_t rgb) {
	return [NSColor colorWithSRGBRed:((rgb >> 16) & 0xFF) / 255.0
	                           green:((rgb >> 8) & 0xFF) / 255.0
	                            blue:(rgb & 0xFF) / 255.0
	                           alpha:1];
}

MRRect mrVisibleFrame(MRRect r) {
	NSRect cr = mrCocoaRect(r);
	NSScreen *best = nil;
	CGFloat bestArea = 0;
	for (NSScreen *s in NSScreen.screens) {
		NSRect i = NSIntersectionRect(s.frame, cr);
		CGFloat area = i.size.width * i.size.height;
		if (area > bestArea) {
			bestArea = area;
			best = s;
		}
	}
	if (best == nil) {
		best = NSScreen.screens.firstObject;
	}
	if (best == nil) {
		return r;
	}
	return mrQuartzRect(best.visibleFrame);
}

int mrPointOnScreen(double x, double y) {
	NSPoint p = NSMakePoint(x, primaryHeight() - y);
	for (NSScreen *s in NSScreen.screens) {
		if (NSMouseInRect(p, s.frame, NO)) {
			return 1;
		}
	}
	return 0;
}
