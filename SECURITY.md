# Security

Report a vulnerability in private: on GitHub, open the **Security** tab and choose **Report a vulnerability**.
Please do not open a public issue. Include the version and the steps. Only the newest release gets fixes;
routers install it by themselves.

What the project promises, and what each release tests:

- The internet side reaches only ping, the ports you open or forward, and ports Docker publishes.
- A network card you did not give a role is treated like the internet.
- The panel never answers the internet side.
- A router installs only what carries the project's signature, and never an older version.
- In observe mode the kernel refuses every change, because the container lacks the permission.

What it cannot protect against: somebody with root on the host, other containers with host networking, or
devices inside a network with full access.
