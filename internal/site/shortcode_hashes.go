package site

// shippedShortcodeHashes lists the SHA-256 of every version of each Pageroom
// template that was ever released. A site file that matches one of them has
// not been edited and is safe to replace. Add the hash of a changed template
// here.
var shippedShortcodeHashes = map[string][]string{
	"pr-align": {
		"0154b2f2feb8d37e3914fc310cd833786487df0302a77324b3ca6f39f20da683",
		"11febde02421334bd86e04afce464d4c0225e86047d1e6012fd45c1e3a78cf90",
		"bf98e14e22ef0e154395258c848aa3eccee5db0aa6066d5621d1d15d27a367f4",
	},
	"pr-button": {
		"3cd358bd71fbb20c5a3a346f8e72f7018a5d283d9532f2290497d4d6184c9f34",
		"4153e00a5f9b901373d187c3c6cbecf80d5bac4d912b15703a4d5ea6b40d96f0",
		"695221ffdba115a21c4e4d558f414dd9715933a962da62f7a85bb0e09e24de6e",
		"acc3e340bc558b1fab666072565c1754a769bc40fae2bfe6dbda6219d1b8700c",
		"d854cdf8bfdb0ea9b2684f6df56bd172da5a83931bc3b5846c4706f7579758a7",
	},
	"pr-card": {
		"080ff09a5105d58b9f1f06bb4013eddc5629bee57e2754d9fab4de6213138da6",
	},
	"pr-cards": {
		"2fc9165a45c677f32139eda6f6101df2ce2aef7d07a4e96cd365482b2a7dd889",
		"5656ec1c393dd0f2129b4a87d382d53bda40b54bb4d6dba5c47fdb34624e96e5",
		"7a3ab7edd770a63ab2277f4b156c56f9220d0ce44763f07b89952d9d3f6a1bad",
	},
	"pr-column": {
		"e1b6833996201937902128bcf200787e3dddbdf709fe4489ea91a883d64c2d44",
	},
	"pr-columns": {
		"734a135f5332649684348d0c823c36bab01960733ac2bc73109f9024f7332303",
		"76788c7fab1fd46df25d000980d252190957273c21835e9e8a4dd70aad61f94f",
	},
	"pr-hero": {
		"4f8767474b7b656b74e7459f85cfdbad9be534f7f18c628beea3222fe7f12d6c",
		"7ac3b8733256a91b173a30e30241eecae0231422fdb59a6af5c56641f94b78b9",
		"d7f371ded8972d27fd33b101992d0e40637d50cb1accdb5104f6d2718a560af8",
		"f763148792ee8eaed404021f1f598dc0755e8cc114a7d988dd0f62f8929ce53e",
	},
	"pr-latest-posts": {
		"90cf0ff29e4b8c7e50c32b85a7bef321e432f6b2123d5e2bcecad7fe5891a6d3",
	},
	"pr-video": {
		"9fabe4eb0c9609b92b6c000943b40e5f52c1650c6c777553fd6537d32b6bf515",
		"f51500cb0ca258e304b874b4827ffa2584febe8488070764b27be27b1afe79f0",
		"f4b54136e5a4ec66939a69391c9ee0baa7cc369aec6394dc8a25d319773ee1f8",
	},
}
