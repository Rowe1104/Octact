Name:           octact
Version:        0.1.0
Release:        1%{?dist}
Summary:        Octact local node
License:        Apache-2.0
ExclusiveArch:  x86_64 aarch64
Source0:        octact
Source1:        octact.service
Source2:        desktop.tar.gz
%global debug_package %{nil}

%description
Offline inputs for the Octact user node and optional desktop resources.

%package core
Summary:        Octact command line and headless user daemon
%description core
Statically linked CLI and user daemon.

%package desktop
Summary:        Optional offline Octact desktop assets
Requires:       octact-core%{?_isa} = %{version}-%{release}
Requires:       gtk3 webkit2gtk4.1
%description desktop
Local resources for a separately reviewed graphical host.

%prep
%build
%install
install -Dm0755 %{SOURCE0} %{buildroot}%{_bindir}/octact
install -Dm0644 %{SOURCE1} %{buildroot}%{_prefix}/lib/systemd/user/octact.service
mkdir -p %{buildroot}%{_datadir}/octact/desktop
tar -xzf %{SOURCE2} --no-same-owner -C %{buildroot}%{_datadir}/octact/desktop
test -f %{buildroot}%{_datadir}/octact/desktop/index.html

%files core
%{_bindir}/octact
%{_prefix}/lib/systemd/user/octact.service

%files desktop
%{_datadir}/octact/desktop
