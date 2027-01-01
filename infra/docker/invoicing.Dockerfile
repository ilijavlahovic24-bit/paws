FROM mcr.microsoft.com/dotnet/sdk:9.0 AS build
WORKDIR /src
# Keep the layout: the csproj reaches proto through a relative path
COPY proto ./proto
COPY services/invoicing/src ./services/invoicing/src
RUN dotnet publish services/invoicing/src/Paws.Invoicing/Paws.Invoicing.csproj -c Release -o /out

FROM mcr.microsoft.com/dotnet/aspnet:9.0
WORKDIR /app
COPY --from=build /out .
USER $APP_UID
ENTRYPOINT ["dotnet", "Paws.Invoicing.dll"]